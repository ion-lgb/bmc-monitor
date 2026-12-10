package alert

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/ion-lgb/bmc-monitor/internal/bus"
	"github.com/ion-lgb/bmc-monitor/internal/model"
	"github.com/ion-lgb/bmc-monitor/internal/store"
)

type alertState struct {
	fingerprint    string
	pendingSince   time.Time
	firing         bool
	eventID        uuid.UUID
	lastNotifiedAt time.Time
	ruleName       string
	severity       string
	targetLabel    string
}

// Engine 实现自研告警状态机（Normal -> Pending -> Firing -> Resolved）、静默匹配与多渠道通知。
type Engine struct {
	bus            *bus.Client
	store          *store.Store
	notifier       *Notifier
	repeatInterval time.Duration

	mu       sync.RWMutex
	rules    []model.AlertRule
	silences []model.AlertSilence
	channels map[uuid.UUID]model.NotificationChannel
	servers  map[uuid.UUID]model.Server
	states   map[string]*alertState
}

func NewEngine(b *bus.Client, st *store.Store) *Engine {
	return &Engine{
		bus:            b,
		store:          st,
		notifier:       NewNotifier(),
		repeatInterval: 4 * time.Hour,
		channels:       map[uuid.UUID]model.NotificationChannel{},
		servers:        map[uuid.UUID]model.Server{},
		states:         map[string]*alertState{},
	}
}

// Run 启动告警评估引擎，消费 NATS 遥测流并周期检查 Zone 采集器在线状态。
func (e *Engine) Run(ctx context.Context) error {
	if err := e.store.EnsureDefaultAlertRules(ctx); err != nil {
		return err
	}
	e.reloadMeta(ctx)
	e.restoreFiringStates(ctx)

	cons, err := e.bus.EnsureAlerterConsumer(ctx)
	if err != nil {
		return err
	}

	slog.Info("bmc-alerter 告警引擎已启动")

	metaTicker := time.NewTicker(15 * time.Second)
	defer metaTicker.Stop()

	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-metaTicker.C:
				e.reloadMeta(ctx)
				e.evaluateCollectors(ctx)
			}
		}
	}()

	for {
		if ctx.Err() != nil {
			return nil
		}
		msgs, err := cons.Fetch(64, jetstream.FetchMaxWait(1*time.Second))
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				continue
			}
			slog.Warn("告警引擎拉取遥测流失败", "err", err)
			time.Sleep(time.Second)
			continue
		}
		for m := range msgs.Messages() {
			var batch model.TelemetryBatch
			if err := json.Unmarshal(m.Data(), &batch); err != nil {
				_ = m.Term()
				continue
			}
			e.EvaluateTelemetry(ctx, batch)
			_ = m.Ack()
		}
	}
}

func (e *Engine) reloadMeta(ctx context.Context) {
	rules, err := e.store.ListAlertRules(ctx)
	if err != nil {
		slog.Warn("加载告警规则失败", "err", err)
		return
	}
	silences, err := e.store.ListActiveAlertSilences(ctx, time.Now().UTC())
	if err != nil {
		slog.Warn("加载静默窗口失败", "err", err)
		return
	}
	channels, err := e.store.ListNotificationChannels(ctx, false)
	if err != nil {
		slog.Warn("加载通知渠道失败", "err", err)
		return
	}
	servers, err := e.store.ListServers(ctx, nil, "")
	if err != nil {
		slog.Warn("加载服务器元信息失败", "err", err)
		return
	}

	chMap := make(map[uuid.UUID]model.NotificationChannel, len(channels))
	for _, ch := range channels {
		if ch.Enabled {
			chMap[ch.ID] = ch
		}
	}
	srvMap := make(map[uuid.UUID]model.Server, len(servers))
	for _, s := range servers {
		srvMap[s.ID] = s
	}

	e.mu.Lock()
	e.rules = rules
	e.silences = silences
	e.channels = chMap
	e.servers = srvMap
	e.mu.Unlock()
}

func (e *Engine) restoreFiringStates(ctx context.Context) {
	events, err := e.store.ListAlertEvents(ctx, model.AlertStatusFiring, nil, 500)
	if err != nil {
		slog.Warn("恢复活跃告警状态失败", "err", err)
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, ev := range events {
		lastNotified := ev.StartedAt
		if ev.LastNotifiedAt != nil {
			lastNotified = *ev.LastNotifiedAt
		}
		e.states[ev.Fingerprint] = &alertState{
			fingerprint:    ev.Fingerprint,
			pendingSince:   ev.StartedAt,
			firing:         true,
			eventID:        ev.ID,
			lastNotifiedAt: lastNotified,
			ruleName:       ev.RuleName,
			severity:       ev.Severity,
			targetLabel:    ev.BMCIP,
		}
	}
	if len(events) > 0 {
		slog.Info("已从数据库恢复活跃告警状态", "count", len(events))
	}
}

// EvaluateTelemetry 对单台主机的最新遥测批次评估所有启用的硬件告警规则。
func (e *Engine) EvaluateTelemetry(ctx context.Context, batch model.TelemetryBatch) {
	e.mu.RLock()
	rules := append([]model.AlertRule(nil), e.rules...)
	srv, hasSrv := e.servers[batch.ServerID]
	e.mu.RUnlock()

	labels := map[string]string{
		"bmc_ip":    batch.BMCIP,
		"zone_name": batch.Zone,
		"server_id": batch.ServerID.String(),
	}
	targetLabel := batch.BMCIP
	if hasSrv {
		labels["site_id"] = srv.SiteID.String()
		labels["site_name"] = srv.SiteName
		if srv.Hostname != "" {
			targetLabel = fmt.Sprintf("%s (%s)", batch.BMCIP, srv.Hostname)
		}
		for k, v := range srv.Tags {
			labels["tag:"+k] = v
		}
	}

	now := batch.CollectedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}

	for _, rule := range rules {
		if !rule.Enabled || rule.MetricType == "collector_offline" {
			continue
		}
		if !MatchScope(rule.ScopeFilter, labels) {
			continue
		}
		matched, val, summary := EvalRuleOnBatch(rule, batch)
		fp := fmt.Sprintf("rule:%s|server:%s", rule.ID.String(), batch.ServerID.String())
		srvID := batch.ServerID
		e.transition(ctx, now, fp, rule, &srvID, targetLabel, labels, matched, val, summary)
	}
}

func (e *Engine) evaluateCollectors(ctx context.Context) {
	zones, err := e.store.ListZones(ctx)
	if err != nil {
		return
	}
	collectors, err := e.bus.ListCollectors(ctx, "")
	if err != nil {
		return
	}
	byZone := map[string]int{}
	for _, c := range collectors {
		byZone[c.Zone]++
	}

	e.mu.RLock()
	rules := append([]model.AlertRule(nil), e.rules...)
	e.mu.RUnlock()

	now := time.Now().UTC()
	for _, rule := range rules {
		if !rule.Enabled || rule.MetricType != "collector_offline" {
			continue
		}
		for _, z := range zones {
			labels := map[string]string{
				"zone_name": z.Name,
				"site_id":   z.SiteID.String(),
			}
			if !MatchScope(rule.ScopeFilter, labels) {
				continue
			}
			offline := byZone[z.Name] == 0
			v := float64(byZone[z.Name])
			fp := fmt.Sprintf("rule:%s|zone:%s", rule.ID.String(), z.Name)
			summary := fmt.Sprintf("采集网段 %s 当前无任何在线 bmc-collector 实例", z.Name)
			e.transition(ctx, now, fp, rule, nil, "zone:"+z.Name, labels, offline, &v, summary)
		}
	}
}

func (e *Engine) transition(
	ctx context.Context,
	now time.Time,
	fp string,
	rule model.AlertRule,
	serverID *uuid.UUID,
	targetLabel string,
	labels map[string]string,
	matched bool,
	val *float64,
	summary string,
) {
	e.mu.Lock()
	st := e.states[fp]

	if !matched {
		if st == nil {
			e.mu.Unlock()
			return
		}
		wasFiring := st.firing
		evID := st.eventID
		delete(e.states, fp)
		e.mu.Unlock()

		if wasFiring {
			_ = e.store.ResolveAlertEvent(ctx, evID, now, "")
			resolvedMsg := NotificationMessage{
				Title:      "告警恢复: " + rule.Name,
				Status:     model.AlertStatusResolved,
				Severity:   rule.Severity,
				RuleName:   rule.Name,
				Target:     targetLabel,
				Summary:    fmt.Sprintf("%s 已恢复正常", rule.Name),
				OccurredAt: now,
			}
			if !e.isSilenced(rule, labels, now) {
				e.dispatchNotification(ctx, rule, resolvedMsg)
			}
			_ = e.bus.PublishRealtimeEvent(model.RealtimeEvent{
				Type:      "alert_resolved",
				Timestamp: now,
				Payload: map[string]any{
					"id": evID, "rule_name": rule.Name, "target": targetLabel, "severity": rule.Severity,
				},
			})
		}
		return
	}

	// 条件满足：Normal -> Pending
	if st == nil {
		st = &alertState{
			fingerprint:  fp,
			pendingSince: now,
			ruleName:     rule.Name,
			severity:     rule.Severity,
			targetLabel:  targetLabel,
		}
		e.states[fp] = st
	}

	forDur := time.Duration(rule.ForDurationSec) * time.Second
	if !st.firing {
		if now.Sub(st.pendingSince) < forDur {
			e.mu.Unlock()
			return
		}
		// Pending -> Firing
		st.firing = true
		st.lastNotifiedAt = now
		e.mu.Unlock()

		ruleID := rule.ID
		notified := now
		created, err := e.store.CreateFiringAlertEvent(ctx, model.AlertEvent{
			Fingerprint:    fp,
			RuleID:         &ruleID,
			ServerID:       serverID,
			Status:         model.AlertStatusFiring,
			StartedAt:      now,
			LastNotifiedAt: &notified,
			Value:          val,
			Summary:        summary,
		})
		if err != nil {
			slog.Error("持久化触发告警失败", "rule", rule.Name, "err", err)
			return
		}

		e.mu.Lock()
		if cur, ok := e.states[fp]; ok {
			cur.eventID = created.ID
		}
		e.mu.Unlock()

		fireMsg := NotificationMessage{
			Title:      "告警触发: " + rule.Name,
			Status:     model.AlertStatusFiring,
			Severity:   rule.Severity,
			RuleName:   rule.Name,
			Target:     targetLabel,
			Summary:    summary,
			OccurredAt: now,
		}
		if !e.isSilenced(rule, labels, now) {
			e.dispatchNotification(ctx, rule, fireMsg)
		}
		_ = e.bus.PublishRealtimeEvent(model.RealtimeEvent{
			Type:      "alert_firing",
			Timestamp: now,
			Payload: map[string]any{
				"id": created.ID, "rule_name": rule.Name, "target": targetLabel,
				"severity": rule.Severity, "summary": summary,
			},
		})
		return
	}

	// 已处于 Firing 状态：检查是否到达重复通知间隔
	shouldRepeat := now.Sub(st.lastNotifiedAt) >= e.repeatInterval
	evID := st.eventID
	if shouldRepeat {
		st.lastNotifiedAt = now
	}
	e.mu.Unlock()

	if shouldRepeat && !e.isSilenced(rule, labels, now) {
		_ = e.store.TouchAlertNotified(ctx, evID, now)
		e.dispatchNotification(ctx, rule, NotificationMessage{
			Title:      "告警持续: " + rule.Name,
			Status:     model.AlertStatusFiring,
			Severity:   rule.Severity,
			RuleName:   rule.Name,
			Target:     targetLabel,
			Summary:    summary,
			OccurredAt: now,
		})
	}
}

func (e *Engine) isSilenced(rule model.AlertRule, labels map[string]string, now time.Time) bool {
	e.mu.RLock()
	silences := append([]model.AlertSilence(nil), e.silences...)
	e.mu.RUnlock()

	allLabels := make(map[string]string, len(labels)+2)
	for k, v := range labels {
		allLabels[k] = v
	}
	allLabels["rule_name"] = rule.Name
	allLabels["severity"] = rule.Severity

	for _, sl := range silences {
		if now.Before(sl.StartsAt) || now.After(sl.EndsAt) {
			continue
		}
		if MatchScope(sl.Matchers, allLabels) {
			return true
		}
	}
	return false
}

func (e *Engine) dispatchNotification(ctx context.Context, rule model.AlertRule, msg NotificationMessage) {
	e.mu.RLock()
	var targets []model.NotificationChannel
	if len(rule.ChannelIDs) > 0 {
		for _, id := range rule.ChannelIDs {
			if ch, ok := e.channels[id]; ok {
				targets = append(targets, ch)
			}
		}
	} else {
		// 规则未限定特定渠道时，推送到所有已启用的通知渠道
		for _, ch := range e.channels {
			targets = append(targets, ch)
		}
	}
	e.mu.RUnlock()

	for _, ch := range targets {
		go func(c model.NotificationChannel) {
			nctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if err := e.notifier.Send(nctx, c, msg); err != nil {
				slog.Error("发送告警通知失败", "channel", c.Name, "rule", rule.Name, "err", err)
			}
		}(ch)
	}
}

// MatchScope 判断目标标签是否匹配规则/静默过滤器（空过滤器匹配所有目标）。
func MatchScope(filter, labels map[string]string) bool {
	for k, expected := range filter {
		expected = strings.TrimSpace(expected)
		if expected == "" || expected == "*" {
			continue
		}
		actual, ok := labels[k]
		if !ok || !strings.EqualFold(strings.TrimSpace(actual), expected) {
			return false
		}
	}
	return true
}

// EvalRuleOnBatch 判断单条规则在给定遥测批次上是否命中。
func EvalRuleOnBatch(rule model.AlertRule, batch model.TelemetryBatch) (bool, *float64, string) {
	switch rule.MetricType {
	case "bmc_unreachable":
		if batch.Scrape.Status == model.StatusDown {
			v := 1.0
			msg := fmt.Sprintf("BMC %s 抓取失败（失联）", batch.BMCIP)
			if batch.Scrape.Error != "" {
				msg += ": " + batch.Scrape.Error
			}
			return true, &v, msg
		}
	case "bmc_partial_failure":
		if batch.Scrape.Status == model.StatusPartial {
			v := 1.0
			return true, &v, fmt.Sprintf("BMC %s 可达但部分采集器异常: %s", batch.BMCIP, batch.Scrape.Error)
		}
	case "cpu_temp_high":
		if batch.Summary.MaxCPUTempC != nil && *batch.Summary.MaxCPUTempC > rule.Threshold {
			v := *batch.Summary.MaxCPUTempC
			return true, &v, fmt.Sprintf("BMC %s CPU 最高温度 %.1f°C 超过阈值 %.1f°C", batch.BMCIP, v, rule.Threshold)
		}
	case "gpu_temp_high":
		if batch.Summary.MaxGPUTempC != nil && *batch.Summary.MaxGPUTempC > rule.Threshold {
			v := *batch.Summary.MaxGPUTempC
			return true, &v, fmt.Sprintf("BMC %s GPU 最高温度 %.1f°C 超过阈值 %.1f°C", batch.BMCIP, v, rule.Threshold)
		}
	case "inlet_temp_high":
		if batch.Summary.InletTempC != nil && *batch.Summary.InletTempC > rule.Threshold {
			v := *batch.Summary.InletTempC
			return true, &v, fmt.Sprintf("BMC %s 进风温度 %.1f°C 超过阈值 %.1f°C", batch.BMCIP, v, rule.Threshold)
		}
	case "fan_sensor_critical":
		for _, sr := range batch.Sensors {
			if sr.Category == model.CategoryFan && isSensorAbnormal(sr.State) {
				return true, sr.Value, fmt.Sprintf("BMC %s 风扇传感器 %s 状态异常 (%s)", batch.BMCIP, sr.Name, sr.State)
			}
		}
	case "psu_sensor_critical":
		for _, sr := range batch.Sensors {
			if strings.Contains(strings.ToLower(sr.Name), "psu") && isSensorAbnormal(sr.State) {
				return true, sr.Value, fmt.Sprintf("BMC %s 电源传感器 %s 状态异常 (%s)", batch.BMCIP, sr.Name, sr.State)
			}
		}
	case "memory_sensor_critical":
		for _, sr := range batch.Sensors {
			lower := strings.ToLower(sr.Name)
			if (strings.Contains(lower, "dimm") || strings.Contains(lower, "mem")) && isSensorAbnormal(sr.State) {
				return true, sr.Value, fmt.Sprintf("BMC %s 内存传感器 %s 状态异常 (%s)", batch.BMCIP, sr.Name, sr.State)
			}
		}
	case "abnormal_sensor_count":
		if float64(batch.Summary.AbnormalSensorCount) >= rule.Threshold {
			v := float64(batch.Summary.AbnormalSensorCount)
			return true, &v, fmt.Sprintf("BMC %s 当前有 %d 个异常传感器", batch.BMCIP, batch.Summary.AbnormalSensorCount)
		}
	}
	return false, nil, ""
}

func isSensorAbnormal(state string) bool {
	return state == model.SensorStateWarning || state == model.SensorStateCritical
}
