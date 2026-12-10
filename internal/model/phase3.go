package model

import (
	"time"

	"github.com/google/uuid"
)

// 角色常量
const (
	RoleAdmin    = "admin"
	RoleOperator = "operator"
	RoleViewer   = "viewer"
)

// 告警状态常量
const (
	AlertStatusFiring   = "firing"
	AlertStatusResolved = "resolved"
)

// 通知渠道类型常量
const (
	ChannelDingTalk = "dingtalk"
	ChannelWeCom    = "wecom"
	ChannelFeishu   = "feishu"
	ChannelWebhook  = "webhook"
	ChannelSMTP     = "smtp"
)

// AlertRule 定义一条可配置的硬件告警规则。
type AlertRule struct {
	ID             uuid.UUID         `json:"id"`
	Name           string            `json:"name"`
	MetricType     string            `json:"metric_type"`
	ConditionExpr  string            `json:"condition_expr"`
	Threshold      float64           `json:"threshold"`
	ForDurationSec int               `json:"for_duration_sec"`
	Severity       string            `json:"severity"` // warning / critical
	ScopeFilter    map[string]string `json:"scope_filter"`
	ChannelIDs     []uuid.UUID       `json:"channel_ids"`
	Enabled        bool              `json:"enabled"`
	CreatedAt      time.Time         `json:"created_at"`
}

// AlertSilence 定义维护静默窗口。
type AlertSilence struct {
	ID        uuid.UUID         `json:"id"`
	Matchers  map[string]string `json:"matchers"`
	StartsAt  time.Time         `json:"starts_at"`
	EndsAt    time.Time         `json:"ends_at"`
	Comment   string            `json:"comment"`
	CreatedBy string            `json:"created_by"`
	CreatedAt time.Time         `json:"created_at"`
}

// AlertEvent 表示一条活跃或已恢复的告警记录。
type AlertEvent struct {
	ID             uuid.UUID  `json:"id"`
	Fingerprint    string     `json:"fingerprint"`
	RuleID         *uuid.UUID `json:"rule_id,omitempty"`
	RuleName       string     `json:"rule_name,omitempty"`
	ServerID       *uuid.UUID `json:"server_id,omitempty"`
	BMCIP          string     `json:"bmc_ip,omitempty"`
	Hostname       string     `json:"hostname,omitempty"`
	SiteName       string     `json:"site_name,omitempty"`
	Severity       string     `json:"severity"`
	Status         string     `json:"status"`
	StartedAt      time.Time  `json:"started_at"`
	ResolvedAt     *time.Time `json:"resolved_at,omitempty"`
	LastNotifiedAt *time.Time `json:"last_notified_at,omitempty"`
	Value          *float64   `json:"value,omitempty"`
	Summary        string     `json:"summary"`
}

// NotificationChannel 描述一个告警通知渠道（敏感配置加密落库，对外脱敏展示）。
type NotificationChannel struct {
	ID        uuid.UUID         `json:"id"`
	Name      string            `json:"name"`
	Type      string            `json:"type"`
	Config    map[string]string `json:"config"`
	Enabled   bool              `json:"enabled"`
	CreatedAt time.Time         `json:"created_at"`
}

// User 表示本地 RBAC 用户。
type User struct {
	ID        uuid.UUID `json:"id"`
	Username  string    `json:"username"`
	Role      string    `json:"role"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
}

// ShareToken 表示只读大屏分享令牌（元信息，不含明文 Token）。
type ShareToken struct {
	ID        uuid.UUID  `json:"id"`
	Name      string     `json:"name"`
	SiteID    *uuid.UUID `json:"site_id,omitempty"`
	SiteName  string     `json:"site_name,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	CreatedBy string     `json:"created_by"`
	CreatedAt time.Time  `json:"created_at"`
}

// AuditLog 表示安全操作审计记录。
type AuditLog struct {
	ID        int64          `json:"id"`
	Actor     string         `json:"actor"`
	Action    string         `json:"action"`
	Target    string         `json:"target"`
	Detail    map[string]any `json:"detail"`
	CreatedAt time.Time      `json:"created_at"`
}

// RealtimeEvent 是经 NATS Core 推送给前端 SSE 的实时通知事件。
type RealtimeEvent struct {
	Type      string    `json:"type"` // alert_firing / alert_resolved
	Timestamp time.Time `json:"timestamp"`
	Payload   any       `json:"payload"`
}
