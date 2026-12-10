package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ion-lgb/bmc-monitor/internal/alert"
	"github.com/ion-lgb/bmc-monitor/internal/model"
)

// --------------------------------------------------------------------------
// 告警规则 / 静默窗口 / 告警事件
// --------------------------------------------------------------------------

var allowedMetricTypes = map[string]bool{
	"bmc_unreachable": true, "bmc_partial_failure": true,
	"cpu_temp_high": true, "gpu_temp_high": true, "inlet_temp_high": true,
	"fan_sensor_critical": true, "psu_sensor_critical": true, "memory_sensor_critical": true,
	"abnormal_sensor_count": true, "collector_offline": true,
}

var allowedChannelTypes = map[string]bool{
	model.ChannelDingTalk: true, model.ChannelWeCom: true,
	model.ChannelFeishu: true, model.ChannelWebhook: true, model.ChannelSMTP: true,
}

func (s *Server) handleListAlertRules(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListAlertRules(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []model.AlertRule{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": items})
}

func (s *Server) handleCreateAlertRule(w http.ResponseWriter, r *http.Request) {
	var body model.AlertRule
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求体 JSON 非法")
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	if body.Name == "" {
		writeError(w, http.StatusBadRequest, "规则名称不能为空")
		return
	}
	if !allowedMetricTypes[body.MetricType] {
		writeError(w, http.StatusBadRequest, "不支持的 metric_type")
		return
	}
	if body.Severity != "critical" && body.Severity != "warning" {
		body.Severity = "warning"
	}
	if body.ForDurationSec < 0 {
		body.ForDurationSec = 0
	}
	if body.ConditionExpr == "" {
		body.ConditionExpr = body.MetricType
	}
	created, err := s.store.CreateAlertRule(r.Context(), body)
	if err != nil {
		writeError(w, http.StatusConflict, "创建告警规则失败: "+err.Error())
		return
	}
	s.store.WriteAuditLog(r.Context(), actorName(r), "alert_rule.create", created.Name, map[string]any{"id": created.ID})
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleUpdateAlertRule(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "rule id 格式非法")
		return
	}
	var body model.AlertRule
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求体 JSON 非法")
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	if body.Name == "" || !allowedMetricTypes[body.MetricType] {
		writeError(w, http.StatusBadRequest, "规则名称或 metric_type 非法")
		return
	}
	if body.Severity != "critical" && body.Severity != "warning" {
		body.Severity = "warning"
	}
	updated, err := s.store.UpdateAlertRule(r.Context(), id, body)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "规则不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusConflict, "更新规则失败: "+err.Error())
		return
	}
	s.store.WriteAuditLog(r.Context(), actorName(r), "alert_rule.update", updated.Name, map[string]any{"id": updated.ID, "enabled": updated.Enabled})
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteAlertRule(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "rule id 格式非法")
		return
	}
	if err := s.store.DeleteAlertRule(r.Context(), id); errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "规则不存在")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.store.WriteAuditLog(r.Context(), actorName(r), "alert_rule.delete", id.String(), nil)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleListAlertSilences(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListAlertSilences(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []model.AlertSilence{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"silences": items})
}

func (s *Server) handleCreateAlertSilence(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Matchers    map[string]string `json:"matchers"`
		DurationMin int               `json:"duration_minutes"`
		StartsAt    *time.Time        `json:"starts_at"`
		EndsAt      *time.Time        `json:"ends_at"`
		Comment     string            `json:"comment"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求体 JSON 非法")
		return
	}
	now := time.Now().UTC()
	starts := now
	if body.StartsAt != nil {
		starts = body.StartsAt.UTC()
	}
	var ends time.Time
	if body.EndsAt != nil {
		ends = body.EndsAt.UTC()
	} else {
		mins := body.DurationMin
		if mins <= 0 {
			mins = 60
		}
		ends = starts.Add(time.Duration(mins) * time.Minute)
	}
	if !ends.After(starts) {
		writeError(w, http.StatusBadRequest, "静默结束时间必须晚于开始时间")
		return
	}

	created, err := s.store.CreateAlertSilence(r.Context(), model.AlertSilence{
		Matchers:  body.Matchers,
		StartsAt:  starts,
		EndsAt:    ends,
		Comment:   strings.TrimSpace(body.Comment),
		CreatedBy: actorName(r),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.store.WriteAuditLog(r.Context(), actorName(r), "alert_silence.create", created.ID.String(), map[string]any{"matchers": created.Matchers})
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleDeleteAlertSilence(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "silence id 格式非法")
		return
	}
	if err := s.store.DeleteAlertSilence(r.Context(), id); errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "静默规则不存在")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.store.WriteAuditLog(r.Context(), actorName(r), "alert_silence.delete", id.String(), nil)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleListAlertEvents(w http.ResponseWriter, r *http.Request) {
	var siteID *uuid.UUID
	if raw := strings.TrimSpace(r.URL.Query().Get("site_id")); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "site_id 格式非法")
			return
		}
		siteID = &id
	}
	siteID = effectiveSiteID(r, siteID)
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	limit := 200
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 500 {
			limit = n
		}
	}
	items, err := s.store.ListAlertEvents(r.Context(), status, siteID, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []model.AlertEvent{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": items})
}

// --------------------------------------------------------------------------
// 通知渠道管理与一键测试
// --------------------------------------------------------------------------

func (s *Server) handleListNotificationChannels(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListNotificationChannels(r.Context(), true)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []model.NotificationChannel{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"channels": items})
}

func (s *Server) handleCreateNotificationChannel(w http.ResponseWriter, r *http.Request) {
	var body model.NotificationChannel
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求体 JSON 非法")
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	if body.Name == "" || !allowedChannelTypes[body.Type] {
		writeError(w, http.StatusBadRequest, "渠道名称或类型非法（支持 dingtalk/wecom/feishu/webhook/smtp）")
		return
	}
	created, err := s.store.CreateNotificationChannel(r.Context(), body)
	if err != nil {
		writeError(w, http.StatusConflict, "创建通知渠道失败: "+err.Error())
		return
	}
	s.store.WriteAuditLog(r.Context(), actorName(r), "channel.create", created.Name, map[string]any{"type": created.Type})
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleDeleteNotificationChannel(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "channel id 格式非法")
		return
	}
	if err := s.store.DeleteNotificationChannel(r.Context(), id); errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "通知渠道不存在")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.store.WriteAuditLog(r.Context(), actorName(r), "channel.delete", id.String(), nil)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleTestNotificationChannel(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "channel id 格式非法")
		return
	}
	ch, err := s.store.GetNotificationChannel(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "通知渠道不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	notifier := alert.NewNotifier()
	if err := notifier.SendTest(r.Context(), *ch); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	s.store.WriteAuditLog(r.Context(), actorName(r), "channel.test", ch.Name, nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "测试消息发送成功"})
}

// --------------------------------------------------------------------------
// RBAC 用户、只读大屏 Share Token 与审计日志（仅 Admin）
// --------------------------------------------------------------------------

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListUsers(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []model.User{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": items})
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Role     string `json:"role"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求体 JSON 非法")
		return
	}
	if strings.TrimSpace(body.Username) == "" || len(body.Password) < 6 {
		writeError(w, http.StatusBadRequest, "用户名不能为空且密码不少于 6 位")
		return
	}
	if roleLevel(body.Role) == 0 {
		writeError(w, http.StatusBadRequest, "角色仅支持 admin / operator / viewer")
		return
	}
	created, err := s.store.CreateUser(r.Context(), body.Username, body.Password, body.Role)
	if err != nil {
		writeError(w, http.StatusConflict, "创建用户失败: "+err.Error())
		return
	}
	s.store.WriteAuditLog(r.Context(), actorName(r), "user.create", created.Username, map[string]any{"role": created.Role})
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "user id 格式非法")
		return
	}
	var body struct {
		Role     string `json:"role"`
		Enabled  bool   `json:"enabled"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求体 JSON 非法")
		return
	}
	if roleLevel(body.Role) == 0 {
		writeError(w, http.StatusBadRequest, "角色仅支持 admin / operator / viewer")
		return
	}
	updated, err := s.store.UpdateUser(r.Context(), id, body.Role, body.Enabled, body.Password)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "用户不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.store.WriteAuditLog(r.Context(), actorName(r), "user.update", updated.Username, map[string]any{"role": updated.Role, "enabled": updated.Enabled})
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "user id 格式非法")
		return
	}
	if p := currentPrincipal(r); p != nil && p.UserID == id {
		writeError(w, http.StatusBadRequest, "不能删除当前登录的管理员账号")
		return
	}
	if err := s.store.DeleteUser(r.Context(), id); errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "用户不存在")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.store.WriteAuditLog(r.Context(), actorName(r), "user.delete", id.String(), nil)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleListShareTokens(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListShareTokens(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []model.ShareToken{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": items})
}

func (s *Server) handleCreateShareToken(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name        string  `json:"name"`
		SiteID      *string `json:"site_id"`
		ExpiresDays int     `json:"expires_days"` // 0 表示永不过期
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求体 JSON 非法")
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	if body.Name == "" {
		writeError(w, http.StatusBadRequest, "分享链接名称不能为空")
		return
	}
	var siteID *uuid.UUID
	if body.SiteID != nil && strings.TrimSpace(*body.SiteID) != "" {
		id, err := uuid.Parse(strings.TrimSpace(*body.SiteID))
		if err != nil {
			writeError(w, http.StatusBadRequest, "site_id 格式非法")
			return
		}
		siteID = &id
	}
	var exp *time.Time
	if body.ExpiresDays > 0 {
		t := time.Now().UTC().Add(time.Duration(body.ExpiresDays) * 24 * time.Hour)
		exp = &t
	}
	meta, rawToken, err := s.store.CreateShareToken(r.Context(), body.Name, siteID, exp, actorName(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.store.WriteAuditLog(r.Context(), actorName(r), "share_token.create", meta.Name, map[string]any{"site_id": siteID})
	writeJSON(w, http.StatusCreated, map[string]any{
		"share_token": meta,
		"raw_token":   rawToken, // 仅此次返回明文，页面提示立即复制
	})
}

func (s *Server) handleDeleteShareToken(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "share token id 格式非法")
		return
	}
	if err := s.store.DeleteShareToken(r.Context(), id); errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "分享令牌不存在")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.store.WriteAuditLog(r.Context(), actorName(r), "share_token.delete", id.String(), nil)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleListAuditLogs(w http.ResponseWriter, r *http.Request) {
	limit := 100
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 500 {
			limit = n
		}
	}
	items, err := s.store.ListAuditLogs(r.Context(), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []model.AuditLog{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": items})
}

// --------------------------------------------------------------------------
// 实时告警事件推送（Server-Sent Events）
// --------------------------------------------------------------------------

func (s *Server) handleEventsStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "当前连接不支持流式推送")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no") // 禁用 Nginx 缓冲

	ch := make(chan []byte, 32)
	sub, err := s.bus.SubscribeRealtimeEvents(func(data []byte) {
		cp := append([]byte(nil), data...)
		select {
		case ch <- cp:
		default:
		}
	})
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "订阅实时事件总线失败")
		return
	}
	defer sub.Unsubscribe()

	_, _ = fmt.Fprintf(w, "event: connected\ndata: {\"ok\":true}\n\n")
	flusher.Flush()

	keepalive := time.NewTicker(25 * time.Second)
	defer keepalive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-keepalive.C:
			_, _ = fmt.Fprintf(w, ": ping\n\n")
			flusher.Flush()
		case payload := <-ch:
			_, _ = fmt.Fprintf(w, "event: alert\ndata: %s\n\n", payload)
			flusher.Flush()
		}
	}
}
