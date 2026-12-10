package api

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ion-lgb/bmc-monitor/internal/auth"
	"github.com/ion-lgb/bmc-monitor/internal/bus"
	"github.com/ion-lgb/bmc-monitor/internal/model"
	"github.com/ion-lgb/bmc-monitor/internal/store"
	"github.com/ion-lgb/bmc-monitor/internal/webui"
)

// Options 配置控制面 HTTP 服务。
type Options struct {
	StaticDir    string
	Tokens       *auth.TokenManager
	CookieSecure bool
}

// Server 是控制面 HTTP API 与静态前端服务。
type Server struct {
	store        *store.Store
	bus          *bus.Client
	tokens       *auth.TokenManager
	staticDir    string
	cookieSecure bool
	mux          *http.ServeMux
}

// New 创建 API 服务实例。
func New(st *store.Store, b *bus.Client, opts Options) *Server {
	s := &Server{
		store:        st,
		bus:          b,
		tokens:       opts.Tokens,
		staticDir:    opts.StaticDir,
		cookieSecure: opts.CookieSecure,
		mux:          http.NewServeMux(),
	}
	s.registerRoutes()
	return s
}

func (s *Server) Handler() http.Handler {
	return withCORS(withGzip(withRequestLog(s.mux)))
}

func (s *Server) registerRoutes() {
	// 公开接口（健康检查、登录与分布式采集器认证拉取）
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	s.mux.HandleFunc("POST /api/v1/auth/login", s.handleLogin)
	s.mux.HandleFunc("POST /api/v1/auth/logout", s.handleLogout)
	s.mux.HandleFunc("GET /api/v1/auth/me", s.handleMe)
	s.mux.HandleFunc("GET /api/v1/collector/targets", s.handleCollectorTargets)

	// 拓扑管理（只读接口允许 Share Token；增删需要 operator）
	s.mux.HandleFunc("GET /api/v1/sites", s.requireAuth(model.RoleViewer, true, s.handleListSites))
	s.mux.HandleFunc("POST /api/v1/sites", s.requireAuth(model.RoleOperator, false, s.handleCreateSite))
	s.mux.HandleFunc("DELETE /api/v1/sites/{id}", s.requireAuth(model.RoleAdmin, false, s.handleDeleteSite))
	s.mux.HandleFunc("GET /api/v1/racks", s.requireAuth(model.RoleViewer, true, s.handleListRacks))
	s.mux.HandleFunc("POST /api/v1/racks", s.requireAuth(model.RoleOperator, false, s.handleCreateRack))
	s.mux.HandleFunc("DELETE /api/v1/racks/{id}", s.requireAuth(model.RoleOperator, false, s.handleDeleteRack))
	s.mux.HandleFunc("GET /api/v1/racks/view", s.requireAuth(model.RoleViewer, true, s.handleRackViews))
	s.mux.HandleFunc("GET /api/v1/zones", s.requireAuth(model.RoleViewer, false, s.handleListZones))
	s.mux.HandleFunc("POST /api/v1/zones", s.requireAuth(model.RoleAdmin, false, s.handleCreateZone))
	s.mux.HandleFunc("DELETE /api/v1/zones/{id}", s.requireAuth(model.RoleAdmin, false, s.handleDeleteZone))
	s.mux.HandleFunc("GET /api/v1/collectors", s.requireAuth(model.RoleViewer, false, s.handleListCollectors))

	// 服务器管理与实时探测
	s.mux.HandleFunc("GET /api/v1/servers", s.requireAuth(model.RoleViewer, true, s.handleListServers))
	s.mux.HandleFunc("POST /api/v1/servers", s.requireAuth(model.RoleOperator, false, s.handleCreateServer))
	s.mux.HandleFunc("POST /api/v1/servers/batch", s.requireAuth(model.RoleOperator, false, s.handleBatchCreateServers))
	s.mux.HandleFunc("POST /api/v1/servers/probe", s.requireAuth(model.RoleOperator, false, s.handleProbeServer))
	s.mux.HandleFunc("GET /api/v1/servers/{id}", s.requireAuth(model.RoleViewer, true, s.handleGetServer))
	s.mux.HandleFunc("PUT /api/v1/servers/{id}", s.requireAuth(model.RoleOperator, false, s.handleUpdateServer))
	s.mux.HandleFunc("DELETE /api/v1/servers/{id}", s.requireAuth(model.RoleOperator, false, s.handleDeleteServer))

	// 总览、时序、SEL 与实时 SSE 推送（允许只读大屏 Share Token）
	s.mux.HandleFunc("GET /api/v1/overview/summary", s.requireAuth(model.RoleViewer, true, s.handleOverviewSummary))
	s.mux.HandleFunc("GET /api/v1/overview/power-series", s.requireAuth(model.RoleViewer, true, s.handleOverviewPowerSeries))
	s.mux.HandleFunc("GET /api/v1/servers/{id}/metrics", s.requireAuth(model.RoleViewer, true, s.handleServerMetrics))
	s.mux.HandleFunc("GET /api/v1/servers/{id}/sensors", s.requireAuth(model.RoleViewer, true, s.handleServerSensors))
	s.mux.HandleFunc("GET /api/v1/servers/{id}/sel", s.requireAuth(model.RoleViewer, true, s.handleServerSEL))
	s.mux.HandleFunc("GET /api/v1/events/stream", s.requireAuth(model.RoleViewer, true, s.handleEventsStream))

	// 告警中心（规则/静默需 operator，通知渠道涉及密钥需 admin）
	s.mux.HandleFunc("GET /api/v1/alert-events", s.requireAuth(model.RoleViewer, true, s.handleListAlertEvents))
	s.mux.HandleFunc("GET /api/v1/alert-rules", s.requireAuth(model.RoleViewer, false, s.handleListAlertRules))
	s.mux.HandleFunc("POST /api/v1/alert-rules", s.requireAuth(model.RoleOperator, false, s.handleCreateAlertRule))
	s.mux.HandleFunc("PUT /api/v1/alert-rules/{id}", s.requireAuth(model.RoleOperator, false, s.handleUpdateAlertRule))
	s.mux.HandleFunc("DELETE /api/v1/alert-rules/{id}", s.requireAuth(model.RoleOperator, false, s.handleDeleteAlertRule))
	s.mux.HandleFunc("GET /api/v1/alert-silences", s.requireAuth(model.RoleViewer, false, s.handleListAlertSilences))
	s.mux.HandleFunc("POST /api/v1/alert-silences", s.requireAuth(model.RoleOperator, false, s.handleCreateAlertSilence))
	s.mux.HandleFunc("DELETE /api/v1/alert-silences/{id}", s.requireAuth(model.RoleOperator, false, s.handleDeleteAlertSilence))
	s.mux.HandleFunc("GET /api/v1/notification-channels", s.requireAuth(model.RoleAdmin, false, s.handleListNotificationChannels))
	s.mux.HandleFunc("POST /api/v1/notification-channels", s.requireAuth(model.RoleAdmin, false, s.handleCreateNotificationChannel))
	s.mux.HandleFunc("DELETE /api/v1/notification-channels/{id}", s.requireAuth(model.RoleAdmin, false, s.handleDeleteNotificationChannel))
	s.mux.HandleFunc("POST /api/v1/notification-channels/{id}/test", s.requireAuth(model.RoleAdmin, false, s.handleTestNotificationChannel))

	// 用户管理、只读分享令牌与审计日志（仅 admin）
	s.mux.HandleFunc("GET /api/v1/users", s.requireAuth(model.RoleAdmin, false, s.handleListUsers))
	s.mux.HandleFunc("POST /api/v1/users", s.requireAuth(model.RoleAdmin, false, s.handleCreateUser))
	s.mux.HandleFunc("PUT /api/v1/users/{id}", s.requireAuth(model.RoleAdmin, false, s.handleUpdateUser))
	s.mux.HandleFunc("DELETE /api/v1/users/{id}", s.requireAuth(model.RoleAdmin, false, s.handleDeleteUser))
	s.mux.HandleFunc("GET /api/v1/share-tokens", s.requireAuth(model.RoleAdmin, false, s.handleListShareTokens))
	s.mux.HandleFunc("POST /api/v1/share-tokens", s.requireAuth(model.RoleAdmin, false, s.handleCreateShareToken))
	s.mux.HandleFunc("DELETE /api/v1/share-tokens/{id}", s.requireAuth(model.RoleAdmin, false, s.handleDeleteShareToken))
	s.mux.HandleFunc("GET /api/v1/audit-logs", s.requireAuth(model.RoleAdmin, false, s.handleListAuditLogs))

	// 前端 SPA 托管
	s.mux.Handle("/", s.spaHandler())
}

// --------------------------------------------------------------------------
// Health & 拓扑接口
// --------------------------------------------------------------------------

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()

	dbOK := s.store.Ping(ctx) == nil
	natsOK := s.bus != nil && s.bus.Healthy()
	code := http.StatusOK
	if !dbOK || !natsOK {
		code = http.StatusServiceUnavailable
	}
	writeJSON(w, code, map[string]any{
		"status": map[bool]string{true: "ok", false: "degraded"}[dbOK && natsOK],
		"db":     dbOK,
		"nats":   natsOK,
	})
}

func (s *Server) handleListSites(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListSites(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []model.Site{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"sites": items})
}

func (s *Server) handleCreateSite(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name                string  `json:"name"`
		Region              string  `json:"region"`
		ElectricityPriceKWh float64 `json:"electricity_price_kwh"`
		CarbonFactorKgKWh   float64 `json:"carbon_factor_kg_kwh"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求体 JSON 非法")
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	if body.Name == "" {
		writeError(w, http.StatusBadRequest, "机房名称不能为空")
		return
	}
	item, err := s.store.CreateSite(r.Context(), body.Name, strings.TrimSpace(body.Region), body.ElectricityPriceKWh, body.CarbonFactorKgKWh)
	if err != nil {
		writeError(w, http.StatusConflict, "创建机房失败: "+err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handleListRacks(w http.ResponseWriter, r *http.Request) {
	var siteID *uuid.UUID
	if raw := strings.TrimSpace(r.URL.Query().Get("site_id")); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "site_id 格式非法")
			return
		}
		siteID = &id
	}
	items, err := s.store.ListRacks(r.Context(), siteID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []model.Rack{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"racks": items})
}

func (s *Server) handleCreateRack(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SiteID           string  `json:"site_id"`
		Name             string  `json:"name"`
		TotalU           int     `json:"total_u"`
		PowerBudgetWatts float64 `json:"power_budget_watts"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求体 JSON 非法")
		return
	}
	siteID, err := uuid.Parse(body.SiteID)
	if err != nil {
		writeError(w, http.StatusBadRequest, "site_id 格式非法")
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	if body.Name == "" {
		writeError(w, http.StatusBadRequest, "机柜名称不能为空")
		return
	}
	item, err := s.store.CreateRack(r.Context(), siteID, body.Name, body.TotalU, body.PowerBudgetWatts)
	if err != nil {
		writeError(w, http.StatusConflict, "创建机柜失败: "+err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handleListZones(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListZones(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []model.Zone{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"zones": items})
}

func (s *Server) handleCreateZone(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SiteID            string `json:"site_id"`
		Name              string `json:"name"`
		ScrapeIntervalSec int    `json:"scrape_interval_sec"`
		Token             string `json:"token"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求体 JSON 非法")
		return
	}
	siteID, err := uuid.Parse(body.SiteID)
	if err != nil {
		writeError(w, http.StatusBadRequest, "site_id 格式非法")
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	if body.Name == "" {
		writeError(w, http.StatusBadRequest, "Zone 名称不能为空")
		return
	}
	item, err := s.store.CreateZone(r.Context(), siteID, body.Name, body.ScrapeIntervalSec, body.Token)
	if err != nil {
		writeError(w, http.StatusConflict, "创建 Zone 失败: "+err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handleListCollectors(w http.ResponseWriter, r *http.Request) {
	zoneFilter := strings.TrimSpace(r.URL.Query().Get("zone"))
	items, err := s.bus.ListCollectors(r.Context(), zoneFilter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []model.CollectorHeartbeat{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"collectors": items})
}

// --------------------------------------------------------------------------
// 服务器 CRUD 与实时探测
// --------------------------------------------------------------------------

type serverPayload struct {
	ZoneID            string            `json:"zone_id"`
	RackID            *string           `json:"rack_id"`
	UPos              *int              `json:"u_pos"`
	Hostname          string            `json:"hostname"`
	BMCIP             string            `json:"bmc_ip"`
	Username          string            `json:"username"`
	Password          string            `json:"password"`
	ProtocolMode      string            `json:"protocol_mode"`
	IPMIDriver        string            `json:"ipmi_driver"`
	IPMIPrivilege     string            `json:"ipmi_privilege"`
	Authcap           *bool             `json:"authcap"`
	EnabledCollectors []string          `json:"enabled_collectors"`
	Tags              map[string]string `json:"tags"`
	Enabled           *bool             `json:"enabled"`
}

func (s *Server) handleListServers(w http.ResponseWriter, r *http.Request) {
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
	zoneName := strings.TrimSpace(r.URL.Query().Get("zone"))
	items, err := s.store.ListServers(r.Context(), siteID, zoneName)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []model.Server{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"servers": items})
}

func (s *Server) handleGetServer(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "server id 格式非法")
		return
	}
	item, err := s.store.GetServer(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "服务器不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if p := currentPrincipal(r); p != nil && p.IsShare && p.ScopedSiteID != nil && item.SiteID != *p.ScopedSiteID {
		writeError(w, http.StatusForbidden, "分享链接仅限查看指定机房服务器")
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleCreateServer(w http.ResponseWriter, r *http.Request) {
	var body serverPayload
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求体 JSON 非法")
		return
	}
	in, errMsg := parseAndValidateServerPayload(body, true)
	if errMsg != "" {
		writeError(w, http.StatusBadRequest, errMsg)
		return
	}
	created, err := s.store.CreateServer(r.Context(), in)
	if err != nil {
		writeError(w, http.StatusConflict, "创建服务器失败: "+err.Error())
		return
	}
	_ = s.bus.NotifyTargetsChanged(created.ZoneName)
	s.store.WriteAuditLog(r.Context(), actorName(r), "server.create", created.BMCIP, map[string]any{"id": created.ID, "hostname": created.Hostname})
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleUpdateServer(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "server id 格式非法")
		return
	}
	var body serverPayload
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求体 JSON 非法")
		return
	}
	in, errMsg := parseAndValidateServerPayload(body, false)
	if errMsg != "" {
		writeError(w, http.StatusBadRequest, errMsg)
		return
	}
	updated, err := s.store.UpdateServer(r.Context(), id, in)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "服务器不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusConflict, "更新服务器失败: "+err.Error())
		return
	}
	_ = s.bus.NotifyTargetsChanged(updated.ZoneName)
	s.store.WriteAuditLog(r.Context(), actorName(r), "server.update", updated.BMCIP, map[string]any{"id": updated.ID})
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteServer(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "server id 格式非法")
		return
	}
	existing, err := s.store.GetServer(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "服务器不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.store.DeleteServer(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, "删除服务器失败: "+err.Error())
		return
	}
	_ = s.bus.NotifyTargetsChanged(existing.ZoneName)
	s.store.WriteAuditLog(r.Context(), actorName(r), "server.delete", existing.BMCIP, map[string]any{"id": id})
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
}

func (s *Server) handleProbeServer(w http.ResponseWriter, r *http.Request) {
	var body model.ProbeRequest
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求体 JSON 非法")
		return
	}
	ip, ok := ValidateIP(body.BMCIP)
	if !ok {
		writeError(w, http.StatusBadRequest, "BMC IP 地址非法")
		return
	}
	body.BMCIP = ip
	if strings.TrimSpace(body.Zone) == "" {
		body.Zone = "default-zone"
	}
	if body.ProtocolMode == "" {
		body.ProtocolMode = model.ProtocolAuto
	}
	if !IsValidProtocolMode(body.ProtocolMode) {
		writeError(w, http.StatusBadRequest, "不支持的 protocol_mode")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	resp, err := s.bus.RequestProbe(ctx, body)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleCollectorTargets(w http.ResponseWriter, r *http.Request) {
	zone := strings.TrimSpace(r.URL.Query().Get("zone"))
	if zone == "" {
		writeError(w, http.StatusBadRequest, "缺少 zone 参数")
		return
	}
	token := r.Header.Get("X-Zone-Token")
	ok, err := s.store.VerifyZoneToken(r.Context(), zone, token)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !ok {
		writeError(w, http.StatusUnauthorized, "Zone Token 无效或 Zone 不存在")
		return
	}
	targets, err := s.store.ListCollectorTargets(r.Context(), zone)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if targets == nil {
		targets = []model.CollectorTarget{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"targets": targets})
}

// --------------------------------------------------------------------------
// 监控总览与单机时序查询
// --------------------------------------------------------------------------

func (s *Server) handleOverviewSummary(w http.ResponseWriter, r *http.Request) {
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
	summary, err := s.store.GetOverviewSummary(r.Context(), siteID, r.URL.Query().Get("range"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) handleOverviewPowerSeries(w http.ResponseWriter, r *http.Request) {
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
	points, err := s.store.GetOverviewPowerSeries(r.Context(), siteID, r.URL.Query().Get("range"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if points == nil {
		points = []model.PowerSeriesPoint{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"points": points})
}

func (s *Server) handleServerMetrics(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "server id 格式非法")
		return
	}
	points, err := s.store.GetServerMetrics(r.Context(), id, r.URL.Query().Get("range"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if points == nil {
		points = []model.HostMetricPoint{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"points": points})
}

func (s *Server) handleServerSensors(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "server id 格式非法")
		return
	}
	series, err := s.store.GetServerSensors(r.Context(), id, r.URL.Query().Get("range"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if series == nil {
		series = []model.SensorSeries{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"sensors": series})
}

// --------------------------------------------------------------------------
// 校验与工具函数
// --------------------------------------------------------------------------

// ValidateIP 严格校验并规范化 IPv4 / IPv6 地址。
func ValidateIP(raw string) (string, bool) {
	addr, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil {
		return "", false
	}
	return addr.String(), true
}

func IsValidProtocolMode(m string) bool {
	switch m {
	case model.ProtocolAuto, model.ProtocolRedfish, model.ProtocolIPMIGo, model.ProtocolIPMIFreeIPMI, model.ProtocolMock:
		return true
	default:
		return false
	}
}

func IsValidIPMIDriver(d string) bool {
	return d == "LAN_2_0" || d == "LAN"
}

func IsValidIPMIPrivilege(p string) bool {
	return p == "administrator" || p == "operator" || p == "user"
}

var allowedCollectors = map[string]bool{
	"ipmi": true, "dcmi": true, "bmc": true, "chassis": true, "sel": true,
}

func parseAndValidateServerPayload(body serverPayload, requirePassword bool) (store.UpsertServerInput, string) {
	zoneID, err := uuid.Parse(strings.TrimSpace(body.ZoneID))
	if err != nil {
		return store.UpsertServerInput{}, "zone_id 格式非法"
	}
	var rackID *uuid.UUID
	if body.RackID != nil && strings.TrimSpace(*body.RackID) != "" {
		rid, err := uuid.Parse(strings.TrimSpace(*body.RackID))
		if err != nil {
			return store.UpsertServerInput{}, "rack_id 格式非法"
		}
		rackID = &rid
	}
	ip, ok := ValidateIP(body.BMCIP)
	if !ok {
		return store.UpsertServerInput{}, "BMC IP 地址格式非法"
	}
	user := strings.TrimSpace(body.Username)
	if user == "" {
		return store.UpsertServerInput{}, "用户名不能为空"
	}
	if requirePassword && body.Password == "" {
		return store.UpsertServerInput{}, "新增服务器时必须提供密码"
	}
	proto := strings.TrimSpace(body.ProtocolMode)
	if proto == "" {
		proto = model.ProtocolAuto
	}
	if !IsValidProtocolMode(proto) {
		return store.UpsertServerInput{}, "不支持的 protocol_mode"
	}
	drv := strings.TrimSpace(body.IPMIDriver)
	if drv == "" {
		drv = "LAN_2_0"
	}
	if !IsValidIPMIDriver(drv) {
		return store.UpsertServerInput{}, "不支持的 ipmi_driver（仅允许 LAN_2_0 / LAN）"
	}
	priv := strings.TrimSpace(body.IPMIPrivilege)
	if priv == "" {
		priv = "administrator"
	}
	if !IsValidIPMIPrivilege(priv) {
		return store.UpsertServerInput{}, "不支持的 ipmi_privilege（仅允许 administrator / operator / user）"
	}

	var cols []string
	for _, c := range body.EnabledCollectors {
		c = strings.TrimSpace(c)
		if !allowedCollectors[c] {
			return store.UpsertServerInput{}, "包含不支持的采集器名称: " + c
		}
		cols = append(cols, c)
	}
	if len(cols) == 0 {
		cols = []string{"ipmi", "dcmi", "bmc", "chassis"}
	}

	authcap := true
	if body.Authcap != nil {
		authcap = *body.Authcap
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}

	return store.UpsertServerInput{
		ZoneID:            zoneID,
		RackID:            rackID,
		UPos:              body.UPos,
		Hostname:          strings.TrimSpace(body.Hostname),
		BMCIP:             ip,
		Username:          user,
		Password:          body.Password,
		ProtocolMode:      proto,
		IPMIDriver:        drv,
		IPMIPrivilege:     priv,
		Authcap:           authcap,
		EnabledCollectors: cols,
		Tags:              body.Tags,
		Enabled:           enabled,
	}, ""
}

func (s *Server) spaHandler() http.Handler {
	// 优先从外部 staticDir 读取（方便开发/容器独立构建），否则回退到内嵌 webui.FS
	var fsys fs.FS
	if s.staticDir != "" {
		if info, err := os.Stat(filepath.Join(s.staticDir, "index.html")); err == nil && !info.IsDir() {
			fsys = os.DirFS(s.staticDir)
		}
	}
	if fsys == nil {
		if embedded, err := webui.FS(); err == nil {
			if _, err := fs.Stat(embedded, "index.html"); err == nil {
				fsys = embedded
			}
		}
	}
	if fsys == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeError(w, http.StatusNotFound, "接口不存在")
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"service": "bmc-monitor v2 API",
				"hint":    "前端静态资源尚未构建，请在 web/ 目录运行 npm run build 或启动 Vite 开发服务器",
			})
		})
	}

	fileServer := http.FileServer(http.FS(fsys))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeError(w, http.StatusNotFound, "接口不存在")
			return
		}
		cleanPath := strings.TrimPrefix(filepath.Clean(r.URL.Path), "/")
		if cleanPath == "" || cleanPath == "." {
			cleanPath = "index.html"
		}
		if _, err := fs.Stat(fsys, cleanPath); err != nil {
			// SPA 客户端路由回退到 index.html
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/"
			fileServer.ServeHTTP(w, r2)
			return
		}
		fileServer.ServeHTTP(w, r)
	})
}

func decodeJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	return dec.Decode(dst)
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Zone-Token, X-Share-Token")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func withRequestLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		if strings.HasPrefix(r.URL.Path, "/api/") {
			slog.Debug("HTTP", "method", r.Method, "path", r.URL.Path, "ms", time.Since(start).Milliseconds())
		}
	})
}

var gzipWriterPool = sync.Pool{
	New: func() any {
		w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
		return w
	},
}

type gzipResponseWriter struct {
	http.ResponseWriter
	gz          *gzip.Writer
	wroteHeader bool
	noBody      bool
	wroteBody   bool
}

func (g *gzipResponseWriter) WriteHeader(status int) {
	if g.wroteHeader {
		return
	}
	g.wroteHeader = true
	if status == http.StatusNoContent || status == http.StatusNotModified || (status >= 100 && status < 200) {
		g.noBody = true
		g.Header().Del("Content-Encoding")
	} else {
		g.Header().Del("Content-Length")
		g.Header().Set("Content-Encoding", "gzip")
	}
	g.ResponseWriter.WriteHeader(status)
}

func (g *gzipResponseWriter) Write(b []byte) (int, error) {
	if !g.wroteHeader {
		g.WriteHeader(http.StatusOK)
	}
	if g.noBody {
		return 0, nil
	}
	g.wroteBody = true
	return g.gz.Write(b)
}

func withGzip(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// SSE 长连接流必须直通以保留 http.Flusher 语义；非 gzip 客户端或预检请求直接跳过
		if r.URL.Path == "/api/v1/events/stream" ||
			r.Method == http.MethodHead ||
			r.Method == http.MethodOptions ||
			!strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			next.ServeHTTP(w, r)
			return
		}
		gz := gzipWriterPool.Get().(*gzip.Writer)
		gz.Reset(w)
		gw := &gzipResponseWriter{ResponseWriter: w, gz: gz}
		defer func() {
			if gw.wroteBody {
				_ = gz.Close()
			}
			gz.Reset(io.Discard)
			gzipWriterPool.Put(gz)
		}()

		w.Header().Add("Vary", "Accept-Encoding")
		next.ServeHTTP(gw, r)
	})
}
