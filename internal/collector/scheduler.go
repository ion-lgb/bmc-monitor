package collector

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/ion-lgb/bmc-monitor/internal/bus"
	"github.com/ion-lgb/bmc-monitor/internal/collector/driver"
	"github.com/ion-lgb/bmc-monitor/internal/collector/normalizer"
	"github.com/ion-lgb/bmc-monitor/internal/model"
)

// TargetSource 定义 Collector 获取本 Zone 目标清单的接口（支持 HTTP 远程拉取或本地直连 Store）。
type TargetSource interface {
	FetchTargets(ctx context.Context, zone string) ([]model.CollectorTarget, error)
}

// HTTPTargetSource 通过认证 HTTPS/HTTP 从 bmc-api 拉取所属 Zone 的目标清单（凭据仅驻留内存不落盘）。
type HTTPTargetSource struct {
	APIBaseURL string
	ZoneToken  string
	HTTPClient *http.Client
}

func (h *HTTPTargetSource) FetchTargets(ctx context.Context, zone string) ([]model.CollectorTarget, error) {
	client := h.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	u := fmt.Sprintf("%s/api/v1/collector/targets?zone=%s", h.APIBaseURL, url.QueryEscape(zone))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	if h.ZoneToken != "" {
		req.Header.Set("X-Zone-Token", h.ZoneToken)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("拉取目标清单失败: HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Targets []model.CollectorTarget `json:"targets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	return payload.Targets, nil
}

// Config 定义 bmc-collector 运行参数。
type Config struct {
	CollectorID    string
	Zone           string
	Version        string
	MaxConcurrency int
	SyncInterval   time.Duration
	AssetInterval  time.Duration
	SELInterval    time.Duration
}

// Scheduler 负责单 Zone 的并发采集调度、每机串行防重入、故障退避、分片协调及即时探测 RPC。
type Scheduler struct {
	cfg      Config
	bus      *bus.Client
	source   TargetSource
	registry *driver.Registry

	mu              sync.RWMutex
	allTargets      []model.CollectorTarget
	assigned        []model.CollectorTarget
	inFlight        map[uuid.UUID]bool
	failStreak      map[uuid.UUID]int
	nextAllowedAt   map[uuid.UUID]time.Time
	lastAssetAt     map[uuid.UUID]time.Time
	lastScrapedAt   map[uuid.UUID]time.Time
	lastSELAt       map[uuid.UUID]time.Time
	lastSELRecordID map[uuid.UUID]string
}

func NewScheduler(cfg Config, b *bus.Client, source TargetSource) *Scheduler {
	if cfg.MaxConcurrency <= 0 {
		cfg.MaxConcurrency = 32
	}
	if cfg.SyncInterval <= 0 {
		cfg.SyncInterval = 30 * time.Second
	}
	if cfg.AssetInterval <= 0 {
		cfg.AssetInterval = 1 * time.Hour
	}
	if cfg.SELInterval <= 0 {
		cfg.SELInterval = 5 * time.Minute
	}
	if cfg.Version == "" {
		cfg.Version = "v2.0.0-alpha.2"
	}
	return &Scheduler{
		cfg:             cfg,
		bus:             b,
		source:          source,
		registry:        driver.NewRegistry(),
		inFlight:        map[uuid.UUID]bool{},
		failStreak:      map[uuid.UUID]int{},
		nextAllowedAt:   map[uuid.UUID]time.Time{},
		lastAssetAt:     map[uuid.UUID]time.Time{},
		lastScrapedAt:   map[uuid.UUID]time.Time{},
		lastSELAt:       map[uuid.UUID]time.Time{},
		lastSELRecordID: map[uuid.UUID]string{},
	}
}

// Run 启动采集器主循环，直至 ctx 取消。
func (s *Scheduler) Run(ctx context.Context) error {
	// 1) 注册即时探测 RPC（bmc.cmd.<zone>.probe）
	probeSub, err := s.bus.SubscribeProbe(s.cfg.Zone, s.handleProbe)
	if err != nil {
		return fmt.Errorf("订阅探测 RPC 失败: %w", err)
	}
	defer probeSub.Unsubscribe()

	// 2) 订阅目标清单变更通知（用户在网页增删服务器后立刻生效）
	refreshCh := make(chan struct{}, 1)
	triggerRefresh := func() {
		select {
		case refreshCh <- struct{}{}:
		default:
		}
	}
	changeSub, err := s.bus.SubscribeTargetsChanged(s.cfg.Zone, triggerRefresh)
	if err != nil {
		slog.Warn("订阅目标变更通知失败，将依赖定时同步", "err", err)
	} else {
		defer changeSub.Unsubscribe()
	}

	// 启动后立即注册心跳、同步目标并更新一次带分片计数的心跳
	s.heartbeat(ctx)
	s.syncTargets(ctx)
	s.heartbeat(ctx)
	s.dispatchDue(ctx)

	hbTicker := time.NewTicker(8 * time.Second)
	syncTicker := time.NewTicker(s.cfg.SyncInterval)
	dispatchTicker := time.NewTicker(1 * time.Second)
	defer hbTicker.Stop()
	defer syncTicker.Stop()
	defer dispatchTicker.Stop()

	slog.Info("bmc-collector 已启动", "collector_id", s.cfg.CollectorID, "zone", s.cfg.Zone, "max_concurrency", s.cfg.MaxConcurrency)

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-hbTicker.C:
			s.recomputeShard(ctx)
			s.heartbeat(ctx)
		case <-syncTicker.C:
			s.syncTargets(ctx)
		case <-refreshCh:
			s.syncTargets(ctx)
		case <-dispatchTicker.C:
			s.dispatchDue(ctx)
		}
	}
}

func (s *Scheduler) heartbeat(ctx context.Context) {
	s.mu.RLock()
	assignedCnt := len(s.assigned)
	totalCnt := len(s.allTargets)
	s.mu.RUnlock()

	err := s.bus.PutCollectorHeartbeat(ctx, model.CollectorHeartbeat{
		CollectorID:  s.cfg.CollectorID,
		Zone:         s.cfg.Zone,
		Version:      s.cfg.Version,
		AssignedCnt:  assignedCnt,
		TotalZoneCnt: totalCnt,
	})
	if err != nil {
		slog.Warn("上报 Collector 心跳失败", "err", err)
	}
}

func (s *Scheduler) syncTargets(ctx context.Context) {
	targets, err := s.source.FetchTargets(ctx, s.cfg.Zone)
	if err != nil {
		slog.Warn("同步采集目标失败", "zone", s.cfg.Zone, "err", err)
		return
	}
	s.mu.Lock()
	s.allTargets = targets
	s.mu.Unlock()
	s.recomputeShard(ctx)
}

func (s *Scheduler) recomputeShard(ctx context.Context) {
	peers, err := s.bus.ListCollectors(ctx, s.cfg.Zone)
	peerIDs := []string{s.cfg.CollectorID}
	if err == nil && len(peers) > 0 {
		seen := map[string]bool{s.cfg.CollectorID: true}
		for _, p := range peers {
			if !seen[p.CollectorID] {
				peerIDs = append(peerIDs, p.CollectorID)
				seen[p.CollectorID] = true
			}
		}
	}

	s.mu.Lock()
	var mine []model.CollectorTarget
	for _, t := range s.allTargets {
		if AssignOwner(t.ServerID, peerIDs) == s.cfg.CollectorID {
			mine = append(mine, t)
		}
	}
	s.assigned = mine
	s.mu.Unlock()
}

func (s *Scheduler) dispatchDue(ctx context.Context) {
	now := time.Now()

	s.mu.Lock()
	var due []model.CollectorTarget
	for _, t := range s.assigned {
		if s.inFlight[t.ServerID] {
			continue
		}
		if nextAt, ok := s.nextAllowedAt[t.ServerID]; ok && now.Before(nextAt) {
			continue
		}
		interval := time.Duration(t.ScrapeIntervalSec) * time.Second
		if interval <= 0 {
			interval = 15 * time.Second
		}
		if last, ok := s.lastScrapedAt[t.ServerID]; ok && now.Sub(last) < interval {
			continue
		}
		s.inFlight[t.ServerID] = true
		due = append(due, t)
		if len(due) >= s.cfg.MaxConcurrency {
			break
		}
	}
	s.mu.Unlock()

	if len(due) == 0 {
		return
	}

	sem := make(chan struct{}, s.cfg.MaxConcurrency)
	for _, target := range due {
		sem <- struct{}{}
		go func(t model.CollectorTarget) {
			defer func() {
				<-sem
				s.mu.Lock()
				delete(s.inFlight, t.ServerID)
				s.mu.Unlock()
			}()
			s.scrapeOne(ctx, t)
		}(target)
	}
}

func (s *Scheduler) scrapeOne(ctx context.Context, target model.CollectorTarget) {
	start := time.Now()

	s.mu.RLock()
	lastAsset := s.lastAssetAt[target.ServerID]
	s.mu.RUnlock()
	includeAsset := lastAsset.IsZero() || time.Since(lastAsset) >= s.cfg.AssetInterval

	drv := s.registry.Resolve(target.ProtocolMode)
	out, err := drv.Collect(ctx, target, includeAsset)
	durMs := int(time.Since(start).Milliseconds())

	if err != nil || out == nil {
		msg := "未知采集错误"
		if err != nil {
			msg = err.Error()
		}
		out = &driver.CollectOutput{
			ProtocolUsed: drv.Name(),
			Status:       model.StatusDown,
			PowerState:   model.PowerUnknown,
			ErrorMessage: msg,
		}
	}

	cpuHint, gpuHint := 0, 0
	if out.Asset != nil {
		cpuHint = out.Asset.CPUCount
		gpuHint = out.Asset.GPUCount
	}
	normSensors, summary := normalizer.Normalize(out.Sensors, out.TotalPowerWatts, cpuHint, gpuHint)

	interval := target.ScrapeIntervalSec
	if interval <= 0 {
		interval = 15
	}
	batch := model.TelemetryBatch{
		SchemaVersion:     1,
		CollectedAt:       time.Now().UTC(),
		CollectorID:       s.cfg.CollectorID,
		Zone:              s.cfg.Zone,
		ServerID:          target.ServerID,
		BMCIP:             target.BMCIP,
		ProtocolUsed:      out.ProtocolUsed,
		SampleIntervalSec: interval,
		Scrape: model.ScrapeInfo{
			Status:     out.Status,
			DurationMs: durMs,
			PowerState: out.PowerState,
			Collectors: out.Collectors,
			Error:      out.ErrorMessage,
		},
		Summary: summary,
		Sensors: normSensors,
		Asset:   out.Asset,
	}

	// 更新节流与故障退避状态
	s.mu.Lock()
	s.lastScrapedAt[target.ServerID] = time.Now()
	if out.Status == model.StatusDown {
		s.failStreak[target.ServerID]++
		streak := s.failStreak[target.ServerID]
		if streak >= 3 {
			// 连续失败 3 次后指数退避，上限 120s，防止大批失联 BMC 拖垮采集池
			backoff := time.Duration(interval) * time.Second * time.Duration(1<<min(streak-2, 3))
			if backoff > 120*time.Second {
				backoff = 120 * time.Second
			}
			s.nextAllowedAt[target.ServerID] = time.Now().Add(backoff)
		}
	} else {
		s.failStreak[target.ServerID] = 0
		delete(s.nextAllowedAt, target.ServerID)
		if out.Asset != nil {
			s.lastAssetAt[target.ServerID] = time.Now()
		}
	}
	s.mu.Unlock()

	if pubErr := s.bus.PublishTelemetry(ctx, batch); pubErr != nil {
		slog.Error("发布遥测消息到 NATS 失败", "server_id", target.ServerID, "bmc_ip", target.BMCIP, "err", pubErr)
	}

	// 低频增量 SEL 采集：仅在主机可达时串行执行，避免与高频传感器并发抢占 BMC Session 槽位
	if out.Status != model.StatusDown {
		s.mu.RLock()
		lastSEL := s.lastSELAt[target.ServerID]
		lastRecID := s.lastSELRecordID[target.ServerID]
		s.mu.RUnlock()

		if lastSEL.IsZero() || time.Since(lastSEL) >= s.cfg.SELInterval {
			selEvents, selErr := drv.CollectSEL(ctx, target, lastRecID)
			s.mu.Lock()
			s.lastSELAt[target.ServerID] = time.Now()
			if selErr == nil && len(selEvents) > 0 {
				s.lastSELRecordID[target.ServerID] = selEvents[len(selEvents)-1].RecordID
			}
			s.mu.Unlock()

			if selErr != nil {
				slog.Debug("采集 SEL 失败（不影响常规遥测）", "bmc_ip", target.BMCIP, "err", selErr)
			} else if len(selEvents) > 0 {
				if err := s.bus.PublishSEL(ctx, model.SELBatch{
					SchemaVersion: 1,
					CollectedAt:   time.Now().UTC(),
					CollectorID:   s.cfg.CollectorID,
					Zone:          s.cfg.Zone,
					ServerID:      target.ServerID,
					BMCIP:         target.BMCIP,
					Events:        selEvents,
				}); err != nil {
					slog.Warn("发布 SEL 批次到 NATS 失败", "bmc_ip", target.BMCIP, "err", err)
				}
			}
		}
	}
}

func (s *Scheduler) handleProbe(ctx context.Context, req model.ProbeRequest) model.ProbeResponse {
	start := time.Now()
	target := model.CollectorTarget{
		ServerID:          uuid.Nil,
		Zone:              req.Zone,
		BMCIP:             req.BMCIP,
		Username:          req.Username,
		Password:          req.Password,
		ProtocolMode:      req.ProtocolMode,
		IPMIDriver:        req.IPMIDriver,
		IPMIPrivilege:     req.IPMIPrivilege,
		Authcap:           req.Authcap,
		EnabledCollectors: req.EnabledCollectors,
	}
	drv := s.registry.Resolve(target.ProtocolMode)
	out, err := drv.Collect(ctx, target, true)
	durMs := int(time.Since(start).Milliseconds())

	if err != nil || out == nil {
		msg := "探测失败"
		if err != nil {
			msg = err.Error()
		}
		return model.ProbeResponse{
			OK:           false,
			ProtocolUsed: drv.Name(),
			Status:       model.StatusDown,
			PowerState:   model.PowerUnknown,
			DurationMs:   durMs,
			Message:      msg,
		}
	}

	ok := out.Status == model.StatusUp || out.Status == model.StatusPartial
	msg := out.ErrorMessage
	if msg == "" {
		msg = fmt.Sprintf("采集正常（协议 %s），共读取 %d 个传感器，耗时 %dms", out.ProtocolUsed, len(out.Sensors), durMs)
	}
	return model.ProbeResponse{
		OK:           ok,
		ProtocolUsed: out.ProtocolUsed,
		Status:       out.Status,
		PowerState:   out.PowerState,
		DurationMs:   durMs,
		Collectors:   out.Collectors,
		SensorCount:  len(out.Sensors),
		Message:      msg,
		Asset:        out.Asset,
	}
}
