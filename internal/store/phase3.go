package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ion-lgb/bmc-monitor/internal/auth"
	"github.com/ion-lgb/bmc-monitor/internal/model"
)

// --------------------------------------------------------------------------
// 默认预置告警规则初始化
// --------------------------------------------------------------------------

// EnsureDefaultAlertRules 在 alert_rules 为空时灌入默认硬件告警模板（对应 v1 全部核心规则 + Collector 失联）。
func (s *Store) EnsureDefaultAlertRules(ctx context.Context) error {
	var cnt int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM alert_rules`).Scan(&cnt); err != nil {
		return err
	}
	if cnt > 0 {
		return nil
	}

	defaults := []struct {
		name, metric, expr, severity string
		threshold                    float64
		forSec                       int
	}{
		{"BMC 失联", "bmc_unreachable", "status == down", "critical", 1, 120},
		{"BMC 部分采集异常", "bmc_partial_failure", "status == partial", "warning", 1, 300},
		{"CPU 温度过高", "cpu_temp_high", "max_cpu_temp_c > threshold", "warning", 90, 300},
		{"GPU 温度过高", "gpu_temp_high", "max_gpu_temp_c > threshold", "warning", 90, 300},
		{"风扇传感器异常", "fan_sensor_critical", "fan_sensor != ok", "critical", 1, 180},
		{"电源传感器异常", "psu_sensor_critical", "psu_sensor != ok", "critical", 1, 180},
		{"内存传感器异常", "memory_sensor_critical", "memory_sensor != ok", "critical", 1, 180},
		{"采集器离线", "collector_offline", "zone_collectors == 0", "critical", 1, 60},
	}

	for _, d := range defaults {
		_, err := s.pool.Exec(ctx, `
			INSERT INTO alert_rules (name, metric_type, condition_expr, threshold, for_duration_sec, severity, scope_filter, enabled)
			VALUES ($1, $2, $3, $4, $5, $6, '{}'::jsonb, TRUE)
			ON CONFLICT (name) DO NOTHING`,
			d.name, d.metric, d.expr, d.threshold, d.forSec, d.severity,
		)
		if err != nil {
			return err
		}
	}
	slog.Info("已初始化默认硬件告警规则模板", "count", len(defaults))
	return nil
}

// --------------------------------------------------------------------------
// 告警规则 CRUD
// --------------------------------------------------------------------------

func (s *Store) ListAlertRules(ctx context.Context) ([]model.AlertRule, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, metric_type, condition_expr, threshold, for_duration_sec,
		       severity, scope_filter, channel_ids, enabled, created_at
		FROM alert_rules ORDER BY created_at ASC, name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.AlertRule
	for rows.Next() {
		var (
			r         model.AlertRule
			scopeJSON []byte
		)
		if err := rows.Scan(
			&r.ID, &r.Name, &r.MetricType, &r.ConditionExpr, &r.Threshold, &r.ForDurationSec,
			&r.Severity, &scopeJSON, &r.ChannelIDs, &r.Enabled, &r.CreatedAt,
		); err != nil {
			return nil, err
		}
		r.ScopeFilter = map[string]string{}
		if len(scopeJSON) > 0 {
			_ = json.Unmarshal(scopeJSON, &r.ScopeFilter)
		}
		if r.ChannelIDs == nil {
			r.ChannelIDs = []uuid.UUID{}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) CreateAlertRule(ctx context.Context, r model.AlertRule) (*model.AlertRule, error) {
	scopeJSON, _ := json.Marshal(nonNilTags(r.ScopeFilter))
	if r.ChannelIDs == nil {
		r.ChannelIDs = []uuid.UUID{}
	}
	var out model.AlertRule
	var outScope []byte
	err := s.pool.QueryRow(ctx, `
		INSERT INTO alert_rules (name, metric_type, condition_expr, threshold, for_duration_sec, severity, scope_filter, channel_ids, enabled)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
		RETURNING id, name, metric_type, condition_expr, threshold, for_duration_sec, severity, scope_filter, channel_ids, enabled, created_at`,
		r.Name, r.MetricType, r.ConditionExpr, r.Threshold, r.ForDurationSec, r.Severity, scopeJSON, r.ChannelIDs, r.Enabled,
	).Scan(&out.ID, &out.Name, &out.MetricType, &out.ConditionExpr, &out.Threshold, &out.ForDurationSec,
		&out.Severity, &outScope, &out.ChannelIDs, &out.Enabled, &out.CreatedAt)
	if err != nil {
		return nil, err
	}
	out.ScopeFilter = map[string]string{}
	_ = json.Unmarshal(outScope, &out.ScopeFilter)
	if out.ChannelIDs == nil {
		out.ChannelIDs = []uuid.UUID{}
	}
	return &out, nil
}

func (s *Store) UpdateAlertRule(ctx context.Context, id uuid.UUID, r model.AlertRule) (*model.AlertRule, error) {
	scopeJSON, _ := json.Marshal(nonNilTags(r.ScopeFilter))
	if r.ChannelIDs == nil {
		r.ChannelIDs = []uuid.UUID{}
	}
	var out model.AlertRule
	var outScope []byte
	err := s.pool.QueryRow(ctx, `
		UPDATE alert_rules
		SET name=$2, metric_type=$3, condition_expr=$4, threshold=$5,
		    for_duration_sec=$6, severity=$7, scope_filter=$8, channel_ids=$9, enabled=$10
		WHERE id=$1
		RETURNING id, name, metric_type, condition_expr, threshold, for_duration_sec, severity, scope_filter, channel_ids, enabled, created_at`,
		id, r.Name, r.MetricType, r.ConditionExpr, r.Threshold, r.ForDurationSec, r.Severity, scopeJSON, r.ChannelIDs, r.Enabled,
	).Scan(&out.ID, &out.Name, &out.MetricType, &out.ConditionExpr, &out.Threshold, &out.ForDurationSec,
		&out.Severity, &outScope, &out.ChannelIDs, &out.Enabled, &out.CreatedAt)
	if err != nil {
		return nil, err
	}
	out.ScopeFilter = map[string]string{}
	_ = json.Unmarshal(outScope, &out.ScopeFilter)
	if out.ChannelIDs == nil {
		out.ChannelIDs = []uuid.UUID{}
	}
	return &out, nil
}

func (s *Store) DeleteAlertRule(ctx context.Context, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM alert_rules WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

// --------------------------------------------------------------------------
// 维护静默窗口 CRUD
// --------------------------------------------------------------------------

func (s *Store) ListAlertSilences(ctx context.Context) ([]model.AlertSilence, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, matchers, starts_at, ends_at, comment, created_by, created_at
		FROM alert_silences ORDER BY ends_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.AlertSilence
	for rows.Next() {
		var (
			item  model.AlertSilence
			mJSON []byte
		)
		if err := rows.Scan(&item.ID, &mJSON, &item.StartsAt, &item.EndsAt, &item.Comment, &item.CreatedBy, &item.CreatedAt); err != nil {
			return nil, err
		}
		item.Matchers = map[string]string{}
		_ = json.Unmarshal(mJSON, &item.Matchers)
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) ListActiveAlertSilences(ctx context.Context, now time.Time) ([]model.AlertSilence, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, matchers, starts_at, ends_at, comment, created_by, created_at
		FROM alert_silences
		WHERE starts_at <= $1 AND ends_at >= $1`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.AlertSilence
	for rows.Next() {
		var (
			item  model.AlertSilence
			mJSON []byte
		)
		if err := rows.Scan(&item.ID, &mJSON, &item.StartsAt, &item.EndsAt, &item.Comment, &item.CreatedBy, &item.CreatedAt); err != nil {
			return nil, err
		}
		item.Matchers = map[string]string{}
		_ = json.Unmarshal(mJSON, &item.Matchers)
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) CreateAlertSilence(ctx context.Context, sl model.AlertSilence) (*model.AlertSilence, error) {
	mJSON, _ := json.Marshal(nonNilTags(sl.Matchers))
	var out model.AlertSilence
	var outJSON []byte
	err := s.pool.QueryRow(ctx, `
		INSERT INTO alert_silences (matchers, starts_at, ends_at, comment, created_by)
		VALUES ($1,$2,$3,$4,$5)
		RETURNING id, matchers, starts_at, ends_at, comment, created_by, created_at`,
		mJSON, sl.StartsAt, sl.EndsAt, sl.Comment, sl.CreatedBy,
	).Scan(&out.ID, &outJSON, &out.StartsAt, &out.EndsAt, &out.Comment, &out.CreatedBy, &out.CreatedAt)
	if err != nil {
		return nil, err
	}
	out.Matchers = map[string]string{}
	_ = json.Unmarshal(outJSON, &out.Matchers)
	return &out, nil
}

func (s *Store) DeleteAlertSilence(ctx context.Context, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM alert_silences WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

// --------------------------------------------------------------------------
// 告警事件持久化与查询
// --------------------------------------------------------------------------

func (s *Store) ListAlertEvents(ctx context.Context, status string, siteID *uuid.UUID, limit int) ([]model.AlertEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	var (
		conds []string
		args  []any
	)
	if st := strings.TrimSpace(status); st != "" && st != "all" {
		args = append(args, st)
		conds = append(conds, fmt.Sprintf("e.status = $%d", len(args)))
	}
	if siteID != nil {
		args = append(args, *siteID)
		conds = append(conds, fmt.Sprintf("z.site_id = $%d", len(args)))
	}
	args = append(args, limit)
	where := ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ")
	}

	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
		SELECT
			e.id, e.fingerprint, e.rule_id, COALESCE(r.name, ''),
			e.server_id, COALESCE(s.bmc_ip, ''), COALESCE(s.hostname, ''), COALESCE(st.name, ''),
			COALESCE(r.severity, 'warning'), e.status, e.started_at, e.resolved_at,
			e.last_notified_at, e.value, e.summary
		FROM alert_events e
		LEFT JOIN alert_rules r ON r.id = e.rule_id
		LEFT JOIN servers s ON s.id = e.server_id
		LEFT JOIN zones z ON z.id = s.zone_id
		LEFT JOIN sites st ON st.id = z.site_id
		%s
		ORDER BY CASE WHEN e.status = 'firing' THEN 0 ELSE 1 END, e.started_at DESC
		LIMIT $%d`, where, len(args)), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.AlertEvent
	for rows.Next() {
		var ev model.AlertEvent
		if err := rows.Scan(
			&ev.ID, &ev.Fingerprint, &ev.RuleID, &ev.RuleName,
			&ev.ServerID, &ev.BMCIP, &ev.Hostname, &ev.SiteName,
			&ev.Severity, &ev.Status, &ev.StartedAt, &ev.ResolvedAt,
			&ev.LastNotifiedAt, &ev.Value, &ev.Summary,
		); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

func (s *Store) CreateFiringAlertEvent(ctx context.Context, ev model.AlertEvent) (*model.AlertEvent, error) {
	var id uuid.UUID
	err := s.pool.QueryRow(ctx, `
		INSERT INTO alert_events (fingerprint, rule_id, server_id, status, started_at, last_notified_at, value, summary)
		VALUES ($1, $2, $3, 'firing', $4, $5, $6, $7)
		RETURNING id`,
		ev.Fingerprint, ev.RuleID, ev.ServerID, ev.StartedAt, ev.LastNotifiedAt, ev.Value, ev.Summary,
	).Scan(&id)
	if err != nil {
		return nil, err
	}
	ev.ID = id
	return &ev, nil
}

func (s *Store) ResolveAlertEvent(ctx context.Context, id uuid.UUID, resolvedAt time.Time, summary string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE alert_events
		SET status = 'resolved', resolved_at = $2, summary = CASE WHEN $3 <> '' THEN $3 ELSE summary END
		WHERE id = $1`, id, resolvedAt, summary)
	return err
}

func (s *Store) TouchAlertNotified(ctx context.Context, id uuid.UUID, notifiedAt time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE alert_events SET last_notified_at = $2 WHERE id = $1`, id, notifiedAt)
	return err
}

// --------------------------------------------------------------------------
// 通知渠道 CRUD（敏感配置 AES-256-GCM 加密存储）
// --------------------------------------------------------------------------

func (s *Store) ListNotificationChannels(ctx context.Context, maskSecrets bool) ([]model.NotificationChannel, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, type, config_ciphertext, enabled, created_at
		FROM notification_channels ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.NotificationChannel
	for rows.Next() {
		var (
			ch      model.NotificationChannel
			encConf string
		)
		if err := rows.Scan(&ch.ID, &ch.Name, &ch.Type, &encConf, &ch.Enabled, &ch.CreatedAt); err != nil {
			return nil, err
		}
		cfg := map[string]string{}
		if plain, err := s.cipher.Decrypt(encConf); err == nil {
			_ = json.Unmarshal([]byte(plain), &cfg)
		}
		if maskSecrets {
			cfg = maskChannelConfig(cfg)
		}
		ch.Config = cfg
		out = append(out, ch)
	}
	return out, rows.Err()
}

func (s *Store) GetNotificationChannel(ctx context.Context, id uuid.UUID) (*model.NotificationChannel, error) {
	var (
		ch      model.NotificationChannel
		encConf string
	)
	err := s.pool.QueryRow(ctx, `
		SELECT id, name, type, config_ciphertext, enabled, created_at
		FROM notification_channels WHERE id = $1`, id,
	).Scan(&ch.ID, &ch.Name, &ch.Type, &encConf, &ch.Enabled, &ch.CreatedAt)
	if err != nil {
		return nil, err
	}
	cfg := map[string]string{}
	if plain, err := s.cipher.Decrypt(encConf); err == nil {
		_ = json.Unmarshal([]byte(plain), &cfg)
	}
	ch.Config = cfg
	return &ch, nil
}

func (s *Store) CreateNotificationChannel(ctx context.Context, ch model.NotificationChannel) (*model.NotificationChannel, error) {
	rawJSON, err := json.Marshal(nonNilTags(ch.Config))
	if err != nil {
		return nil, err
	}
	enc, err := s.cipher.Encrypt(string(rawJSON))
	if err != nil {
		return nil, err
	}
	var out model.NotificationChannel
	err = s.pool.QueryRow(ctx, `
		INSERT INTO notification_channels (name, type, config_ciphertext, enabled)
		VALUES ($1, $2, $3, $4)
		RETURNING id, name, type, enabled, created_at`,
		ch.Name, ch.Type, enc, ch.Enabled,
	).Scan(&out.ID, &out.Name, &out.Type, &out.Enabled, &out.CreatedAt)
	if err != nil {
		return nil, err
	}
	out.Config = maskChannelConfig(ch.Config)
	return &out, nil
}

func (s *Store) DeleteNotificationChannel(ctx context.Context, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM notification_channels WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

func maskChannelConfig(cfg map[string]string) map[string]string {
	out := make(map[string]string, len(cfg))
	for k, v := range cfg {
		lk := strings.ToLower(k)
		if v != "" && (strings.Contains(lk, "secret") || strings.Contains(lk, "pass") || strings.Contains(lk, "token")) {
			out[k] = "******"
		} else {
			out[k] = v
		}
	}
	return out
}

// --------------------------------------------------------------------------
// RBAC 用户、只读大屏 Share Token 与审计日志
// --------------------------------------------------------------------------

// EnsureBootstrapAdmin 在 users 表为空时创建初始管理员账号。
func (s *Store) EnsureBootstrapAdmin(ctx context.Context, username, password string) error {
	var cnt int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&cnt); err != nil {
		return err
	}
	if cnt > 0 {
		return nil
	}
	if strings.TrimSpace(username) == "" {
		username = "admin"
	}
	if password == "" {
		password = "admin123"
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO users (username, password_hash, role, enabled)
		VALUES ($1, $2, 'admin', TRUE)
		ON CONFLICT (username) DO NOTHING`, username, hash)
	if err != nil {
		return err
	}
	slog.Info("已初始化默认管理员账号", "username", username)
	return nil
}

func (s *Store) AuthenticateUser(ctx context.Context, username, password string) (*model.User, error) {
	var (
		u    model.User
		hash string
	)
	err := s.pool.QueryRow(ctx, `
		SELECT id, username, password_hash, role, enabled, created_at
		FROM users WHERE username = $1`, strings.TrimSpace(username),
	).Scan(&u.ID, &u.Username, &hash, &u.Role, &u.Enabled, &u.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errors.New("用户名或密码错误")
	}
	if err != nil {
		return nil, err
	}
	if !u.Enabled {
		return nil, errors.New("该账号已被禁用")
	}
	if !auth.VerifyPassword(password, hash) {
		return nil, errors.New("用户名或密码错误")
	}
	return &u, nil
}

func (s *Store) ListUsers(ctx context.Context) ([]model.User, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, username, role, enabled, created_at
		FROM users ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.User
	for rows.Next() {
		var u model.User
		if err := rows.Scan(&u.ID, &u.Username, &u.Role, &u.Enabled, &u.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) CreateUser(ctx context.Context, username, password, role string) (*model.User, error) {
	hash, err := auth.HashPassword(password)
	if err != nil {
		return nil, err
	}
	var u model.User
	err = s.pool.QueryRow(ctx, `
		INSERT INTO users (username, password_hash, role, enabled)
		VALUES ($1, $2, $3, TRUE)
		RETURNING id, username, role, enabled, created_at`,
		strings.TrimSpace(username), hash, role,
	).Scan(&u.ID, &u.Username, &u.Role, &u.Enabled, &u.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (s *Store) UpdateUser(ctx context.Context, id uuid.UUID, role string, enabled bool, newPassword string) (*model.User, error) {
	var u model.User
	if newPassword != "" {
		hash, err := auth.HashPassword(newPassword)
		if err != nil {
			return nil, err
		}
		err = s.pool.QueryRow(ctx, `
			UPDATE users SET role=$2, enabled=$3, password_hash=$4 WHERE id=$1
			RETURNING id, username, role, enabled, created_at`,
			id, role, enabled, hash,
		).Scan(&u.ID, &u.Username, &u.Role, &u.Enabled, &u.CreatedAt)
		if err != nil {
			return nil, err
		}
		return &u, nil
	}
	err := s.pool.QueryRow(ctx, `
		UPDATE users SET role=$2, enabled=$3 WHERE id=$1
		RETURNING id, username, role, enabled, created_at`,
		id, role, enabled,
	).Scan(&u.ID, &u.Username, &u.Role, &u.Enabled, &u.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (s *Store) DeleteUser(ctx context.Context, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

// CreateShareToken 创建只读大屏分享令牌，明文 Token 仅在创建时返回一次。
func (s *Store) CreateShareToken(ctx context.Context, name string, siteID *uuid.UUID, expiresAt *time.Time, createdBy string) (*model.ShareToken, string, error) {
	raw, hash, err := auth.GenerateShareToken()
	if err != nil {
		return nil, "", err
	}
	var st model.ShareToken
	err = s.pool.QueryRow(ctx, `
		INSERT INTO share_tokens (name, token_hash, site_id, expires_at, created_by)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, name, site_id, expires_at, created_by, created_at`,
		strings.TrimSpace(name), hash, siteID, expiresAt, createdBy,
	).Scan(&st.ID, &st.Name, &st.SiteID, &st.ExpiresAt, &st.CreatedBy, &st.CreatedAt)
	if err != nil {
		return nil, "", err
	}
	return &st, raw, nil
}

func (s *Store) ListShareTokens(ctx context.Context) ([]model.ShareToken, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT t.id, t.name, t.site_id, COALESCE(s.name, ''), t.expires_at, t.created_by, t.created_at
		FROM share_tokens t
		LEFT JOIN sites s ON s.id = t.site_id
		ORDER BY t.created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.ShareToken
	for rows.Next() {
		var st model.ShareToken
		if err := rows.Scan(&st.ID, &st.Name, &st.SiteID, &st.SiteName, &st.ExpiresAt, &st.CreatedBy, &st.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

// ValidateShareToken 校验只读分享令牌是否有效且未过期。
func (s *Store) ValidateShareToken(ctx context.Context, rawToken string) (*model.ShareToken, error) {
	hash := auth.HashToken(rawToken)
	var st model.ShareToken
	err := s.pool.QueryRow(ctx, `
		SELECT t.id, t.name, t.site_id, COALESCE(s.name, ''), t.expires_at, t.created_by, t.created_at
		FROM share_tokens t
		LEFT JOIN sites s ON s.id = t.site_id
		WHERE t.token_hash = $1`, hash,
	).Scan(&st.ID, &st.Name, &st.SiteID, &st.SiteName, &st.ExpiresAt, &st.CreatedBy, &st.CreatedAt)
	if err != nil {
		return nil, err
	}
	if st.ExpiresAt != nil && time.Now().After(*st.ExpiresAt) {
		return nil, errors.New("分享链接已过期")
	}
	return &st, nil
}

func (s *Store) DeleteShareToken(ctx context.Context, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM share_tokens WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

func (s *Store) WriteAuditLog(ctx context.Context, actor, action, target string, detail map[string]any) {
	if detail == nil {
		detail = map[string]any{}
	}
	b, _ := json.Marshal(detail)
	_, err := s.pool.Exec(ctx, `
		INSERT INTO audit_logs (actor, action, target, detail)
		VALUES ($1, $2, $3, $4)`, actor, action, target, b)
	if err != nil {
		slog.Warn("写入审计日志失败", "action", action, "err", err)
	}
}

func (s *Store) ListAuditLogs(ctx context.Context, limit int) ([]model.AuditLog, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, actor, action, target, detail, created_at
		FROM audit_logs ORDER BY id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.AuditLog
	for rows.Next() {
		var (
			item model.AuditLog
			d    []byte
		)
		if err := rows.Scan(&item.ID, &item.Actor, &item.Action, &item.Target, &d, &item.CreatedAt); err != nil {
			return nil, err
		}
		item.Detail = map[string]any{}
		_ = json.Unmarshal(d, &item.Detail)
		out = append(out, item)
	}
	return out, rows.Err()
}
