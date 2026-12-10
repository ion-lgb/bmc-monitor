package store

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ion-lgb/bmc-monitor/internal/crypto"
	"github.com/ion-lgb/bmc-monitor/internal/model"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// Store 封装 PostgreSQL + TimescaleDB 的全部元数据与时序访问。
type Store struct {
	pool   *pgxpool.Pool
	cipher *crypto.Cipher
}

// New 创建数据库连接池。
func New(ctx context.Context, dsn string, cipher *crypto.Cipher) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("解析数据库 DSN 失败: %w", err)
	}
	cfg.MaxConns = 25
	cfg.MinConns = 2
	cfg.MaxConnLifetime = 30 * time.Minute

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("创建数据库连接池失败: %w", err)
	}
	var lastErr error
	for attempt := 0; attempt < 5; attempt++ {
		if err := pool.Ping(ctx); err == nil {
			return &Store{pool: pool, cipher: cipher}, nil
		} else {
			lastErr = err
		}
		select {
		case <-ctx.Done():
			pool.Close()
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
	pool.Close()
	return nil, fmt.Errorf("连接 PostgreSQL 失败: %w", lastErr)
}

// Close 关闭连接池。
func (s *Store) Close() {
	s.pool.Close()
}

// Ping 检查数据库连通性。
func (s *Store) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

// MetricRowCounts 返回 host_metrics 与 sensor_metrics 当前总行数（供压测与运维观测使用）。
func (s *Store) MetricRowCounts(ctx context.Context) (hostRows int64, sensorRows int64, err error) {
	if err = s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM host_metrics`).Scan(&hostRows); err != nil {
		return 0, 0, err
	}
	if err = s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM sensor_metrics`).Scan(&sensorRows); err != nil {
		return 0, 0, err
	}
	return hostRows, sensorRows, nil
}

// Migrate 执行内置 SQL 迁移（使用 PostgreSQL Advisory Lock 串行化，防止多服务同时启动发生 DDL 竞态）。
// 001_init.sql 建基础表与 Hypertable；002_timescale_policies.sql 逐条在事务外建连续聚合与压缩策略。
func (s *Store) Migrate(ctx context.Context) error {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("获取迁移连接失败: %w", err)
	}
	defer conn.Release()

	const migrateLockKey int64 = 8824001
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, migrateLockKey); err != nil {
		return fmt.Errorf("获取迁移分布式锁失败: %w", err)
	}
	defer func() {
		_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock($1)`, migrateLockKey)
	}()

	initSQL, err := migrationsFS.ReadFile("migrations/001_init.sql")
	if err != nil {
		return fmt.Errorf("读取 001_init.sql 失败: %w", err)
	}
	if _, err := conn.Exec(ctx, string(initSQL)); err != nil {
		return fmt.Errorf("执行 001_init.sql 失败: %w", err)
	}

	policySQL, err := migrationsFS.ReadFile("migrations/002_timescale_policies.sql")
	if err != nil {
		return fmt.Errorf("读取 002_timescale_policies.sql 失败: %w", err)
	}
	for _, stmt := range splitSQLStatements(string(policySQL)) {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			// 幂等兼容：TimescaleDB 在重复设置压缩属性时会报 already enabled
			if strings.Contains(strings.ToLower(err.Error()), "already") {
				continue
			}
			slog.Warn("执行 TimescaleDB 策略语句失败（不影响基础功能）", "err", err)
		}
	}
	return nil
}

func splitSQLStatements(sql string) []string {
	var out []string
	var cur strings.Builder
	for _, line := range strings.Split(sql, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "--") {
			continue
		}
		cur.WriteString(line)
		cur.WriteByte('\n')
		if strings.HasSuffix(trimmed, ";") {
			stmt := strings.TrimSpace(cur.String())
			if stmt != "" {
				out = append(out, stmt)
			}
			cur.Reset()
		}
	}
	if rest := strings.TrimSpace(cur.String()); rest != "" {
		out = append(out, rest)
	}
	return out
}

// --------------------------------------------------------------------------
// 拓扑：Sites / Racks / Zones
// --------------------------------------------------------------------------

func (s *Store) ListSites(ctx context.Context) ([]model.Site, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, region, electricity_price_kwh, carbon_factor_kg_kwh, created_at
		FROM sites ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.Site
	for rows.Next() {
		var item model.Site
		if err := rows.Scan(&item.ID, &item.Name, &item.Region, &item.ElectricityPriceKWh, &item.CarbonFactorKgKWh, &item.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) CreateSite(ctx context.Context, name, region string, price, carbon float64) (*model.Site, error) {
	if price <= 0 {
		price = 0.85
	}
	if carbon <= 0 {
		carbon = 0.58
	}
	var item model.Site
	err := s.pool.QueryRow(ctx, `
		INSERT INTO sites (name, region, electricity_price_kwh, carbon_factor_kg_kwh)
		VALUES ($1, $2, $3, $4)
		RETURNING id, name, region, electricity_price_kwh, carbon_factor_kg_kwh, created_at`,
		name, region, price, carbon,
	).Scan(&item.ID, &item.Name, &item.Region, &item.ElectricityPriceKWh, &item.CarbonFactorKgKWh, &item.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &item, nil
}

func (s *Store) ListRacks(ctx context.Context, siteID *uuid.UUID) ([]model.Rack, error) {
	var (
		rows pgx.Rows
		err  error
	)
	if siteID != nil {
		rows, err = s.pool.Query(ctx, `
			SELECT id, site_id, name, total_u, power_budget_watts, created_at
			FROM racks WHERE site_id = $1 ORDER BY name ASC`, *siteID)
	} else {
		rows, err = s.pool.Query(ctx, `
			SELECT id, site_id, name, total_u, power_budget_watts, created_at
			FROM racks ORDER BY name ASC`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.Rack
	for rows.Next() {
		var item model.Rack
		if err := rows.Scan(&item.ID, &item.SiteID, &item.Name, &item.TotalU, &item.PowerBudgetWatts, &item.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) CreateRack(ctx context.Context, siteID uuid.UUID, name string, totalU int, powerBudget float64) (*model.Rack, error) {
	if totalU <= 0 {
		totalU = 42
	}
	if powerBudget <= 0 {
		powerBudget = 6000
	}
	var item model.Rack
	err := s.pool.QueryRow(ctx, `
		INSERT INTO racks (site_id, name, total_u, power_budget_watts)
		VALUES ($1, $2, $3, $4)
		RETURNING id, site_id, name, total_u, power_budget_watts, created_at`,
		siteID, name, totalU, powerBudget,
	).Scan(&item.ID, &item.SiteID, &item.Name, &item.TotalU, &item.PowerBudgetWatts, &item.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &item, nil
}

func (s *Store) ListZones(ctx context.Context) ([]model.Zone, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, site_id, name, scrape_interval_sec, created_at
		FROM zones ORDER BY name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.Zone
	for rows.Next() {
		var item model.Zone
		if err := rows.Scan(&item.ID, &item.SiteID, &item.Name, &item.ScrapeIntervalSec, &item.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) CreateZone(ctx context.Context, siteID uuid.UUID, name string, intervalSec int, rawToken string) (*model.Zone, error) {
	if intervalSec <= 0 {
		intervalSec = 15
	}
	tokenHash := ""
	if rawToken != "" {
		sum := sha256.Sum256([]byte(rawToken))
		tokenHash = hex.EncodeToString(sum[:])
	}
	var item model.Zone
	err := s.pool.QueryRow(ctx, `
		INSERT INTO zones (site_id, name, token_hash, scrape_interval_sec)
		VALUES ($1, $2, $3, $4)
		RETURNING id, site_id, name, scrape_interval_sec, created_at`,
		siteID, name, tokenHash, intervalSec,
	).Scan(&item.ID, &item.SiteID, &item.Name, &item.ScrapeIntervalSec, &item.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &item, nil
}

// VerifyZoneToken 验证分布式 Collector 提供的 Zone Token。
// 如果 Zone 未配置 token_hash（开发环境默认），放行。
func (s *Store) VerifyZoneToken(ctx context.Context, zoneName, rawToken string) (bool, error) {
	var storedHash string
	err := s.pool.QueryRow(ctx, `SELECT token_hash FROM zones WHERE name = $1`, zoneName).Scan(&storedHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if storedHash == "" {
		return true, nil
	}
	sum := sha256.Sum256([]byte(rawToken))
	return hex.EncodeToString(sum[:]) == storedHash, nil
}

// --------------------------------------------------------------------------
// 服务器 CRUD 与凭据加密
// --------------------------------------------------------------------------

// UpsertServerInput 表示新增或更新服务器的参数。
type UpsertServerInput struct {
	ZoneID            uuid.UUID
	RackID            *uuid.UUID
	UPos              *int
	Hostname          string
	BMCIP             string
	Username          string
	Password          string // 更新时留空表示沿用旧密码
	ProtocolMode      string
	IPMIDriver        string
	IPMIPrivilege     string
	Authcap           bool
	EnabledCollectors []string
	Tags              map[string]string
	Enabled           bool
}

func (s *Store) CreateServer(ctx context.Context, in UpsertServerInput) (*model.Server, error) {
	if in.Password == "" {
		return nil, errors.New("新增服务器时必须提供密码")
	}
	encPass, err := s.cipher.Encrypt(in.Password)
	if err != nil {
		return nil, err
	}
	tagsJSON, err := json.Marshal(nonNilTags(in.Tags))
	if err != nil {
		return nil, err
	}
	collectors := in.EnabledCollectors
	if len(collectors) == 0 {
		collectors = []string{"ipmi", "dcmi", "bmc", "chassis"}
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var id uuid.UUID
	err = tx.QueryRow(ctx, `
		INSERT INTO servers (
			zone_id, rack_id, u_pos, hostname, bmc_ip,
			protocol_mode, ipmi_driver, ipmi_privilege, authcap,
			enabled_collectors, tags, enabled
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
		RETURNING id`,
		in.ZoneID, in.RackID, in.UPos, in.Hostname, in.BMCIP,
		in.ProtocolMode, in.IPMIDriver, in.IPMIPrivilege, in.Authcap,
		collectors, tagsJSON, in.Enabled,
	).Scan(&id)
	if err != nil {
		return nil, err
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO server_credentials (server_id, username, password_ciphertext, key_version)
		VALUES ($1, $2, $3, $4)`,
		id, in.Username, encPass, s.cipher.Version(),
	)
	if err != nil {
		return nil, err
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO server_live_state (server_id, status, power_state)
		VALUES ($1, 'unknown', 'unknown')
		ON CONFLICT (server_id) DO NOTHING`, id)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return s.GetServer(ctx, id)
}

func (s *Store) UpdateServer(ctx context.Context, id uuid.UUID, in UpsertServerInput) (*model.Server, error) {
	tagsJSON, err := json.Marshal(nonNilTags(in.Tags))
	if err != nil {
		return nil, err
	}
	collectors := in.EnabledCollectors
	if len(collectors) == 0 {
		collectors = []string{"ipmi", "dcmi", "bmc", "chassis"}
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	tag, err := tx.Exec(ctx, `
		UPDATE servers
		SET zone_id=$2, rack_id=$3, u_pos=$4, hostname=$5, bmc_ip=$6,
		    protocol_mode=$7, ipmi_driver=$8, ipmi_privilege=$9, authcap=$10,
		    enabled_collectors=$11, tags=$12, enabled=$13, updated_at=NOW()
		WHERE id=$1`,
		id, in.ZoneID, in.RackID, in.UPos, in.Hostname, in.BMCIP,
		in.ProtocolMode, in.IPMIDriver, in.IPMIPrivilege, in.Authcap,
		collectors, tagsJSON, in.Enabled,
	)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, pgx.ErrNoRows
	}

	if in.Password != "" {
		encPass, err := s.cipher.Encrypt(in.Password)
		if err != nil {
			return nil, err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO server_credentials (server_id, username, password_ciphertext, key_version, updated_at)
			VALUES ($1, $2, $3, $4, NOW())
			ON CONFLICT (server_id) DO UPDATE
			SET username=EXCLUDED.username,
			    password_ciphertext=EXCLUDED.password_ciphertext,
			    key_version=EXCLUDED.key_version,
			    updated_at=NOW()`,
			id, in.Username, encPass, s.cipher.Version(),
		)
		if err != nil {
			return nil, err
		}
	} else {
		_, err = tx.Exec(ctx, `
			UPDATE server_credentials SET username=$2, updated_at=NOW() WHERE server_id=$1`,
			id, in.Username,
		)
		if err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return s.GetServer(ctx, id)
}

// DeleteServer 删除服务器及其历史时序数据（延续 v1 删除即清空历史的体验）。
func (s *Store) DeleteServer(ctx context.Context, id uuid.UUID) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	tag, err := tx.Exec(ctx, `DELETE FROM servers WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	if _, err := tx.Exec(ctx, `DELETE FROM host_metrics WHERE server_id = $1`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM sensor_metrics WHERE server_id = $1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

const serverListSelectSQL = `
SELECT
	s.id, s.zone_id, z.name, z.site_id, st.name,
	s.rack_id, COALESCE(r.name, ''), s.u_pos,
	s.hostname, s.bmc_ip, COALESCE(c.username, ''),
	s.protocol_mode, s.ipmi_driver, s.ipmi_privilege, s.authcap,
	s.enabled_collectors, s.tags, s.enabled, s.created_at, s.updated_at,
	l.status, l.power_state, l.protocol_used, l.last_seen_at, l.scrape_duration_ms,
	l.total_power_watts, l.inlet_temp_c, l.outlet_temp_c,
	l.max_cpu_temp_c, l.max_gpu_temp_c, l.psu_efficiency_pct,
	l.abnormal_sensor_count, l.last_error,
	a.vendor, a.model, a.serial_number, a.bmc_firmware, a.bios_version,
	a.cpu_model, a.cpu_count, a.memory_total_gb, a.gpu_count, NULL::jsonb, a.updated_at
FROM servers s
JOIN zones z ON z.id = s.zone_id
JOIN sites st ON st.id = z.site_id
LEFT JOIN racks r ON r.id = s.rack_id
LEFT JOIN server_credentials c ON c.server_id = s.id
LEFT JOIN server_live_state l ON l.server_id = s.id
LEFT JOIN server_assets a ON a.server_id = s.id
`

const serverSelectSQL = `
SELECT
	s.id, s.zone_id, z.name, z.site_id, st.name,
	s.rack_id, COALESCE(r.name, ''), s.u_pos,
	s.hostname, s.bmc_ip, COALESCE(c.username, ''),
	s.protocol_mode, s.ipmi_driver, s.ipmi_privilege, s.authcap,
	s.enabled_collectors, s.tags, s.enabled, s.created_at, s.updated_at,
	l.status, l.power_state, l.protocol_used, l.last_seen_at, l.scrape_duration_ms,
	l.total_power_watts, l.inlet_temp_c, l.outlet_temp_c,
	l.max_cpu_temp_c, l.max_gpu_temp_c, l.psu_efficiency_pct,
	l.abnormal_sensor_count, l.last_error,
	a.vendor, a.model, a.serial_number, a.bmc_firmware, a.bios_version,
	a.cpu_model, a.cpu_count, a.memory_total_gb, a.gpu_count, a.hardware_detail, a.updated_at
FROM servers s
JOIN zones z ON z.id = s.zone_id
JOIN sites st ON st.id = z.site_id
LEFT JOIN racks r ON r.id = s.rack_id
LEFT JOIN server_credentials c ON c.server_id = s.id
LEFT JOIN server_live_state l ON l.server_id = s.id
LEFT JOIN server_assets a ON a.server_id = s.id
`

func scanServerRow(rows pgx.Row) (*model.Server, error) {
	var (
		srv      model.Server
		tagsJSON []byte

		lStatus, lPower, lProto, lErr *string
		lSeen                         *time.Time
		lDur, lAbn                    *int
		lPow, lIn, lOut, lCPU, lGPU   *float64
		lPSU                          *float64

		aVendor, aModel, aSN, aBMC, aBIOS, aCPUModel *string
		aCPUs, aMemGB, aGPUs                         *int
		aDetailJSON                                  []byte
		aUpdated                                     *time.Time
	)

	err := rows.Scan(
		&srv.ID, &srv.ZoneID, &srv.ZoneName, &srv.SiteID, &srv.SiteName,
		&srv.RackID, &srv.RackName, &srv.UPos,
		&srv.Hostname, &srv.BMCIP, &srv.Username,
		&srv.ProtocolMode, &srv.IPMIDriver, &srv.IPMIPrivilege, &srv.Authcap,
		&srv.EnabledCollectors, &tagsJSON, &srv.Enabled, &srv.CreatedAt, &srv.UpdatedAt,
		&lStatus, &lPower, &lProto, &lSeen, &lDur,
		&lPow, &lIn, &lOut,
		&lCPU, &lGPU, &lPSU,
		&lAbn, &lErr,
		&aVendor, &aModel, &aSN, &aBMC, &aBIOS,
		&aCPUModel, &aCPUs, &aMemGB, &aGPUs, &aDetailJSON, &aUpdated,
	)
	if err != nil {
		return nil, err
	}

	if len(tagsJSON) > 2 {
		srv.Tags = map[string]string{}
		_ = json.Unmarshal(tagsJSON, &srv.Tags)
	}

	if lStatus != nil {
		live := &model.ServerLiveState{
			ServerID:         srv.ID,
			Status:           *lStatus,
			TotalPowerWatts:  lPow,
			InletTempC:       lIn,
			OutletTempC:      lOut,
			MaxCPUTempC:      lCPU,
			MaxGPUTempC:      lGPU,
			PSUEfficiencyPct: lPSU,
		}
		if lPower != nil {
			live.PowerState = *lPower
		}
		if lProto != nil {
			live.ProtocolUsed = *lProto
		}
		if lSeen != nil {
			live.LastSeenAt = *lSeen
		}
		if lDur != nil {
			live.ScrapeDurationMs = *lDur
		}
		if lAbn != nil {
			live.AbnormalSensorCount = *lAbn
		}
		if lErr != nil {
			live.LastError = *lErr
		}
		srv.Live = live
	}

	if aVendor != nil {
		asset := &model.ServerAsset{
			ServerID:      srv.ID,
			Vendor:        derefStr(aVendor),
			Model:         derefStr(aModel),
			SerialNumber:  derefStr(aSN),
			BMCFirmware:   derefStr(aBMC),
			BIOSVersion:   derefStr(aBIOS),
			CPUModel:      derefStr(aCPUModel),
			CPUCount:      derefInt(aCPUs),
			MemoryTotalGB: derefInt(aMemGB),
			GPUCount:      derefInt(aGPUs),
		}
		if len(aDetailJSON) > 2 {
			asset.HardwareDetail = map[string]any{}
			_ = json.Unmarshal(aDetailJSON, &asset.HardwareDetail)
		}
		if aUpdated != nil {
			asset.UpdatedAt = *aUpdated
		}
		srv.Asset = asset
	}

	return &srv, nil
}

func (s *Store) ListServers(ctx context.Context, siteID *uuid.UUID, zoneName string) ([]model.Server, error) {
	var (
		conds []string
		args  []any
	)
	if siteID != nil {
		args = append(args, *siteID)
		conds = append(conds, fmt.Sprintf("z.site_id = $%d", len(args)))
	}
	if zoneName != "" {
		args = append(args, zoneName)
		conds = append(conds, fmt.Sprintf("z.name = $%d", len(args)))
	}
	q := serverListSelectSQL
	if len(conds) > 0 {
		q += " WHERE " + strings.Join(conds, " AND ")
	}
	q += " ORDER BY s.bmc_ip ASC"

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.Server, 0, 64)
	for rows.Next() {
		srv, err := scanServerRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *srv)
	}
	return out, rows.Err()
}

func (s *Store) GetServer(ctx context.Context, id uuid.UUID) (*model.Server, error) {
	row := s.pool.QueryRow(ctx, serverSelectSQL+" WHERE s.id = $1", id)
	return scanServerRow(row)
}

// ListCollectorTargets 返回指定 Zone 下所有启用的采集目标（含解密后的凭据，仅在内存传输）。
func (s *Store) ListCollectorTargets(ctx context.Context, zoneName string) ([]model.CollectorTarget, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT
			s.id, z.name, s.hostname, s.bmc_ip,
			c.username, c.password_ciphertext,
			s.protocol_mode, s.ipmi_driver, s.ipmi_privilege, s.authcap,
			s.enabled_collectors, z.scrape_interval_sec
		FROM servers s
		JOIN zones z ON z.id = s.zone_id
		JOIN server_credentials c ON c.server_id = s.id
		WHERE z.name = $1 AND s.enabled = TRUE
		ORDER BY s.id ASC`, zoneName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.CollectorTarget
	for rows.Next() {
		var (
			t       model.CollectorTarget
			encPass string
		)
		if err := rows.Scan(
			&t.ServerID, &t.Zone, &t.Hostname, &t.BMCIP,
			&t.Username, &encPass,
			&t.ProtocolMode, &t.IPMIDriver, &t.IPMIPrivilege, &t.Authcap,
			&t.EnabledCollectors, &t.ScrapeIntervalSec,
		); err != nil {
			return nil, err
		}
		plain, err := s.cipher.Decrypt(encPass)
		if err != nil {
			slog.Error("解密 BMC 凭据失败，跳过该目标", "server_id", t.ServerID, "bmc_ip", t.BMCIP, "err", err)
			continue
		}
		t.Password = plain
		out = append(out, t)
	}
	return out, rows.Err()
}

// --------------------------------------------------------------------------
// 高吞吐批量入库（bmc-ingester 调用）
// --------------------------------------------------------------------------

// IngestTelemetryBatches 将一批 TelemetryBatch 写入 TimescaleDB 并更新热态与资产快照。
func (s *Store) IngestTelemetryBatches(ctx context.Context, batches []model.TelemetryBatch) error {
	if len(batches) == 0 {
		return nil
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	// 1) COPY 写入 host_metrics
	hostRows := make([][]any, 0, len(batches))
	sensorRows := make([][]any, 0, len(batches)*24)
	latestByServer := make(map[uuid.UUID]model.TelemetryBatch, len(batches))

	for _, b := range batches {
		interval := b.SampleIntervalSec
		if interval <= 0 {
			interval = 15
		}
		hostRows = append(hostRows, []any{
			b.CollectedAt,
			b.ServerID,
			model.StatusToSmallInt(b.Scrape.Status),
			model.PowerToSmallInt(b.Scrape.PowerState),
			b.Scrape.DurationMs,
			int16(interval),
			toFloat32Ptr(b.Summary.TotalPowerWatts),
			toFloat32Ptr(b.Summary.InletTempC),
			toFloat32Ptr(b.Summary.OutletTempC),
			toFloat32Ptr(b.Summary.MaxCPUTempC),
			toFloat32Ptr(b.Summary.MaxGPUTempC),
			toFloat32Ptr(b.Summary.PSUEfficiencyPct),
			int16(b.Summary.AbnormalSensorCount),
		})

		for _, sr := range b.Sensors {
			sensorRows = append(sensorRows, []any{
				b.CollectedAt,
				b.ServerID,
				sr.Key,
				model.CategoryToSmallInt(sr.Category),
				toFloat32Ptr(sr.Value),
				model.SensorStateToSmallInt(sr.State),
			})
		}

		prev, exists := latestByServer[b.ServerID]
		if !exists || b.CollectedAt.After(prev.CollectedAt) {
			latestByServer[b.ServerID] = b
		}
	}

	_, err = tx.CopyFrom(
		ctx,
		pgx.Identifier{"host_metrics"},
		[]string{
			"time", "server_id", "scrape_status", "power_state",
			"scrape_duration_ms", "sample_interval_sec",
			"total_power_watts", "inlet_temp_c", "outlet_temp_c",
			"max_cpu_temp_c", "max_gpu_temp_c", "psu_efficiency_pct",
			"abnormal_sensor_count",
		},
		pgx.CopyFromRows(hostRows),
	)
	if err != nil {
		return fmt.Errorf("COPY host_metrics 失败: %w", err)
	}

	if len(sensorRows) > 0 {
		_, err = tx.CopyFrom(
			ctx,
			pgx.Identifier{"sensor_metrics"},
			[]string{"time", "server_id", "sensor_key", "category", "value", "state"},
			pgx.CopyFromRows(sensorRows),
		)
		if err != nil {
			return fmt.Errorf("COPY sensor_metrics 失败: %w", err)
		}
	}

	// 2) 使用 pgx.Batch 流水线批量更新热态表 server_live_state 与资产表 server_assets
	// 使用 WHERE EXISTS 防止已删除主机触发外键错误中止事务（SQLSTATE 25P02）
	pgBatch := &pgx.Batch{}
	for _, b := range latestByServer {
		pgBatch.Queue(`
			INSERT INTO server_live_state (
				server_id, status, power_state, protocol_used, last_seen_at,
				scrape_duration_ms, total_power_watts, inlet_temp_c, outlet_temp_c,
				max_cpu_temp_c, max_gpu_temp_c, psu_efficiency_pct,
				abnormal_sensor_count, last_error
			)
			SELECT $1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14
			WHERE EXISTS (SELECT 1 FROM servers WHERE id = $1::uuid)
			ON CONFLICT (server_id) DO UPDATE SET
				status=EXCLUDED.status,
				power_state=EXCLUDED.power_state,
				protocol_used=EXCLUDED.protocol_used,
				last_seen_at=EXCLUDED.last_seen_at,
				scrape_duration_ms=EXCLUDED.scrape_duration_ms,
				total_power_watts=EXCLUDED.total_power_watts,
				inlet_temp_c=EXCLUDED.inlet_temp_c,
				outlet_temp_c=EXCLUDED.outlet_temp_c,
				max_cpu_temp_c=EXCLUDED.max_cpu_temp_c,
				max_gpu_temp_c=EXCLUDED.max_gpu_temp_c,
				psu_efficiency_pct=EXCLUDED.psu_efficiency_pct,
				abnormal_sensor_count=EXCLUDED.abnormal_sensor_count,
				last_error=EXCLUDED.last_error`,
			b.ServerID, b.Scrape.Status, b.Scrape.PowerState, b.ProtocolUsed, b.CollectedAt,
			b.Scrape.DurationMs, b.Summary.TotalPowerWatts, b.Summary.InletTempC, b.Summary.OutletTempC,
			b.Summary.MaxCPUTempC, b.Summary.MaxGPUTempC, b.Summary.PSUEfficiencyPct,
			b.Summary.AbnormalSensorCount, b.Scrape.Error,
		)

		if b.Asset != nil {
			detailJSON, _ := json.Marshal(b.Asset.HardwareDetail)
			if len(detailJSON) == 0 {
				detailJSON = []byte("{}")
			}
			pgBatch.Queue(`
				INSERT INTO server_assets (
					server_id, vendor, model, serial_number, bmc_firmware, bios_version,
					cpu_model, cpu_count, memory_total_gb, gpu_count, hardware_detail, updated_at
				)
				SELECT $1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,NOW()
				WHERE EXISTS (SELECT 1 FROM servers WHERE id = $1::uuid)
				ON CONFLICT (server_id) DO UPDATE SET
					vendor=CASE WHEN EXCLUDED.vendor <> '' THEN EXCLUDED.vendor ELSE server_assets.vendor END,
					model=CASE WHEN EXCLUDED.model <> '' THEN EXCLUDED.model ELSE server_assets.model END,
					serial_number=CASE WHEN EXCLUDED.serial_number <> '' THEN EXCLUDED.serial_number ELSE server_assets.serial_number END,
					bmc_firmware=CASE WHEN EXCLUDED.bmc_firmware <> '' THEN EXCLUDED.bmc_firmware ELSE server_assets.bmc_firmware END,
					bios_version=CASE WHEN EXCLUDED.bios_version <> '' THEN EXCLUDED.bios_version ELSE server_assets.bios_version END,
					cpu_model=CASE WHEN EXCLUDED.cpu_model <> '' THEN EXCLUDED.cpu_model ELSE server_assets.cpu_model END,
					cpu_count=GREATEST(EXCLUDED.cpu_count, server_assets.cpu_count),
					memory_total_gb=GREATEST(EXCLUDED.memory_total_gb, server_assets.memory_total_gb),
					gpu_count=GREATEST(EXCLUDED.gpu_count, server_assets.gpu_count),
					hardware_detail=EXCLUDED.hardware_detail,
					updated_at=NOW()`,
				b.ServerID, b.Asset.Vendor, b.Asset.Model, b.Asset.SerialNumber,
				b.Asset.BMCFirmware, b.Asset.BIOSVersion, b.Asset.CPUModel,
				b.Asset.CPUCount, b.Asset.MemoryTotalGB, b.Asset.GPUCount, detailJSON,
			)
		}
	}

	br := tx.SendBatch(ctx, pgBatch)
	for i := 0; i < pgBatch.Len(); i++ {
		if _, err := br.Exec(); err != nil {
			_ = br.Close()
			return fmt.Errorf("批量更新热态/资产表失败: %w", err)
		}
	}
	if err := br.Close(); err != nil {
		return fmt.Errorf("关闭批量更新结果集失败: %w", err)
	}

	return tx.Commit(ctx)
}

// --------------------------------------------------------------------------
// 监控总览与单机时序查询（自动按时间范围选择粒度）
// --------------------------------------------------------------------------

// ParseRange 解析前端传入的时间范围（15m / 1h / 6h / 24h / 7d / 30d）。
func ParseRange(raw string) (time.Duration, string) {
	switch raw {
	case "15m":
		return 15 * time.Minute, "15m"
	case "6h":
		return 6 * time.Hour, "6h"
	case "24h":
		return 24 * time.Hour, "24h"
	case "7d":
		return 7 * 24 * time.Hour, "7d"
	case "30d":
		return 30 * 24 * time.Hour, "30d"
	default:
		return time.Hour, "1h"
	}
}

func (s *Store) GetOverviewSummary(ctx context.Context, siteID *uuid.UUID, rangeStr string) (*model.OverviewSummary, error) {
	dur, label := ParseRange(rangeStr)
	since := time.Now().Add(-dur)

	summary := &model.OverviewSummary{
		RangeLabel:          label,
		ElectricityPriceKWh: 0.85,
		CarbonFactorKgKWh:   0.58,
	}

	// 读取电价与碳排系数
	if siteID != nil {
		_ = s.pool.QueryRow(ctx, `SELECT electricity_price_kwh, carbon_factor_kg_kwh FROM sites WHERE id = $1`, *siteID).
			Scan(&summary.ElectricityPriceKWh, &summary.CarbonFactorKgKWh)
	} else {
		_ = s.pool.QueryRow(ctx, `SELECT AVG(electricity_price_kwh), AVG(carbon_factor_kg_kwh) FROM sites`).
			Scan(&summary.ElectricityPriceKWh, &summary.CarbonFactorKgKWh)
	}

	// 1) 从热态快照表汇总实时状态
	var (
		args  []any
		where string
	)
	if siteID != nil {
		args = append(args, *siteID)
		where = "WHERE z.site_id = $1"
	}

	err := s.pool.QueryRow(ctx, fmt.Sprintf(`
		SELECT
			COUNT(s.id),
			COUNT(*) FILTER (WHERE COALESCE(l.status, 'unknown') = 'up'),
			COUNT(*) FILTER (WHERE l.status = 'partial'),
			COUNT(*) FILTER (WHERE l.status = 'down'),
			COUNT(*) FILTER (WHERE COALESCE(l.status, 'unknown') = 'unknown'),
			COUNT(*) FILTER (WHERE l.power_state = 'on'),
			COALESCE(SUM(l.total_power_watts) FILTER (WHERE l.status IN ('up', 'partial')), 0),
			AVG(l.psu_efficiency_pct) FILTER (WHERE l.status IN ('up', 'partial')),
			MIN(l.inlet_temp_c) FILTER (WHERE l.status IN ('up', 'partial')),
			AVG(l.outlet_temp_c - l.inlet_temp_c) FILTER (WHERE l.status IN ('up', 'partial') AND l.outlet_temp_c IS NOT NULL AND l.inlet_temp_c IS NOT NULL),
			MAX(l.max_cpu_temp_c) FILTER (WHERE l.status IN ('up', 'partial')),
			MAX(l.max_gpu_temp_c) FILTER (WHERE l.status IN ('up', 'partial')),
			COALESCE(SUM(a.cpu_count), 0),
			COALESCE(SUM(a.gpu_count), 0),
			COALESCE(SUM(l.abnormal_sensor_count), 0)
		FROM servers s
		JOIN zones z ON z.id = s.zone_id
		LEFT JOIN server_live_state l ON l.server_id = s.id
		LEFT JOIN server_assets a ON a.server_id = s.id
		%s`, where), args...,
	).Scan(
		&summary.TotalServers,
		&summary.OnlineServers,
		&summary.PartialServers,
		&summary.DownServers,
		&summary.UnknownServers,
		&summary.PoweredOnServers,
		&summary.TotalPowerWatts,
		&summary.AvgPSUEfficiencyPct,
		&summary.MinInletTempC,
		&summary.AvgDeltaTC,
		&summary.MaxCPUTempC,
		&summary.MaxGPUTempC,
		&summary.TotalCPUs,
		&summary.TotalGPUs,
		&summary.AbnormalSensorTotal,
	)
	if err != nil {
		return nil, err
	}

	// 2) 逐样本积分计算精确耗电量（kWh）—— 延续 v1 实测经验，绝不用 avg * window
	// 长周期自动路由到 TimescaleDB 连续聚合视图（默认开启实时聚合，兼顾已物化与最新未物化数据）
	eArgs := []any{since}
	eJoin := ""
	var energySQL string
	if dur >= 7*24*time.Hour {
		eWhere := "WHERE hm.bucket >= $1"
		if siteID != nil {
			eArgs = append(eArgs, *siteID)
			eJoin = "JOIN servers s ON s.id = hm.server_id JOIN zones z ON z.id = s.zone_id"
			eWhere += " AND z.site_id = $2"
		}
		energySQL = fmt.Sprintf(`SELECT COALESCE(SUM(hm.energy_wh), 0) FROM host_metrics_1h hm %s %s`, eJoin, eWhere)
	} else if dur >= 24*time.Hour {
		eWhere := "WHERE hm.bucket >= $1"
		if siteID != nil {
			eArgs = append(eArgs, *siteID)
			eJoin = "JOIN servers s ON s.id = hm.server_id JOIN zones z ON z.id = s.zone_id"
			eWhere += " AND z.site_id = $2"
		}
		energySQL = fmt.Sprintf(`SELECT COALESCE(SUM(hm.energy_wh), 0) FROM host_metrics_1m hm %s %s`, eJoin, eWhere)
	} else {
		eWhere := "WHERE hm.time >= $1"
		if siteID != nil {
			eArgs = append(eArgs, *siteID)
			eJoin = "JOIN servers s ON s.id = hm.server_id JOIN zones z ON z.id = s.zone_id"
			eWhere += " AND z.site_id = $2"
		}
		energySQL = fmt.Sprintf(`SELECT COALESCE(SUM(COALESCE(hm.total_power_watts, 0) * hm.sample_interval_sec) / 3600.0, 0) FROM host_metrics hm %s %s`, eJoin, eWhere)
	}

	var energyWh float64
	err = s.pool.QueryRow(ctx, energySQL, eArgs...).Scan(&energyWh)
	if err != nil {
		return nil, err
	}

	summary.EnergyKWh = energyWh / 1000.0
	summary.EstimatedCost = summary.EnergyKWh * summary.ElectricityPriceKWh
	summary.CarbonKg = summary.EnergyKWh * summary.CarbonFactorKgKWh
	return summary, nil
}

func (s *Store) GetOverviewPowerSeries(ctx context.Context, siteID *uuid.UUID, rangeStr string) ([]model.PowerSeriesPoint, error) {
	dur, _ := ParseRange(rangeStr)
	since := time.Now().Add(-dur)
	bucket := chooseBucketInterval(dur)

	args := []any{bucket, since}
	join := ""
	tableName, timeCol, powerCol, inletCol := "host_metrics", "hm.time", "hm.total_power_watts", "hm.inlet_temp_c"
	if dur >= 7*24*time.Hour {
		tableName, timeCol, powerCol, inletCol = "host_metrics_1h", "hm.bucket", "hm.avg_power_watts", "hm.avg_inlet_temp_c"
	} else if dur >= 24*time.Hour {
		tableName, timeCol, powerCol, inletCol = "host_metrics_1m", "hm.bucket", "hm.avg_power_watts", "hm.avg_inlet_temp_c"
	}
	where := fmt.Sprintf("WHERE %s >= $2", timeCol)
	if siteID != nil {
		args = append(args, *siteID)
		join = "JOIN servers s ON s.id = hm.server_id JOIN zones z ON z.id = s.zone_id"
		where += " AND z.site_id = $3"
	}

	// 先按 (bucket, server_id) 求单机该时间桶平均功耗，再按 bucket 求和，防止单桶内多样本叠加失真
	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
		WITH per_host AS (
			SELECT
				time_bucket($1::interval, %s) AS b,
				hm.server_id,
				AVG(%s) AS p_w,
				AVG(%s) AS in_c
			FROM %s hm
			%s
			%s
			GROUP BY b, hm.server_id
		)
		SELECT
			b,
			COALESCE(SUM(p_w), 0),
			COUNT(server_id),
			AVG(in_c)
		FROM per_host
		GROUP BY b
		ORDER BY b ASC`, timeCol, powerCol, inletCol, tableName, join, where), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.PowerSeriesPoint
	for rows.Next() {
		var pt model.PowerSeriesPoint
		if err := rows.Scan(&pt.Time, &pt.TotalPowerWatts, &pt.ActiveServers, &pt.AvgInletTempC); err != nil {
			return nil, err
		}
		out = append(out, pt)
	}
	return out, rows.Err()
}

func (s *Store) GetServerMetrics(ctx context.Context, serverID uuid.UUID, rangeStr string) ([]model.HostMetricPoint, error) {
	dur, _ := ParseRange(rangeStr)
	since := time.Now().Add(-dur)
	bucket := chooseBucketInterval(dur)

	var query string
	switch {
	case dur >= 7*24*time.Hour:
		query = `
			SELECT
				time_bucket($1::interval, bucket) AS b,
				AVG(avg_power_watts),
				AVG(avg_inlet_temp_c),
				AVG(avg_outlet_temp_c),
				MAX(max_cpu_temp_c),
				MAX(max_gpu_temp_c)
			FROM host_metrics_1h
			WHERE server_id = $2 AND bucket >= $3
			GROUP BY b
			ORDER BY b ASC`
	case dur >= 24*time.Hour:
		query = `
			SELECT
				time_bucket($1::interval, bucket) AS b,
				AVG(avg_power_watts),
				AVG(avg_inlet_temp_c),
				AVG(avg_outlet_temp_c),
				MAX(max_cpu_temp_c),
				MAX(max_gpu_temp_c)
			FROM host_metrics_1m
			WHERE server_id = $2 AND bucket >= $3
			GROUP BY b
			ORDER BY b ASC`
	default:
		query = `
			SELECT
				time_bucket($1::interval, time) AS b,
				AVG(total_power_watts),
				AVG(inlet_temp_c),
				AVG(outlet_temp_c),
				MAX(max_cpu_temp_c),
				MAX(max_gpu_temp_c)
			FROM host_metrics
			WHERE server_id = $2 AND time >= $3
			GROUP BY b
			ORDER BY b ASC`
	}

	rows, err := s.pool.Query(ctx, query, bucket, serverID, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.HostMetricPoint
	for rows.Next() {
		var pt model.HostMetricPoint
		if err := rows.Scan(&pt.Time, &pt.TotalPowerWatts, &pt.InletTempC, &pt.OutletTempC, &pt.MaxCPUTempC, &pt.MaxGPUTempC); err != nil {
			return nil, err
		}
		out = append(out, pt)
	}
	return out, rows.Err()
}

func (s *Store) GetServerSensors(ctx context.Context, serverID uuid.UUID, rangeStr string) ([]model.SensorSeries, error) {
	dur, _ := ParseRange(rangeStr)
	since := time.Now().Add(-dur)
	bucket := chooseBucketInterval(dur)

	rows, err := s.pool.Query(ctx, `
		SELECT
			sensor_key,
			MAX(category),
			MAX(state),
			time_bucket($1::interval, time) AS b,
			AVG(value)
		FROM sensor_metrics
		WHERE server_id = $2 AND time >= $3
		GROUP BY sensor_key, b
		ORDER BY sensor_key ASC, b ASC`, bucket, serverID, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	byKey := make(map[string]*model.SensorSeries)
	var keys []string

	for rows.Next() {
		var (
			key      string
			catInt   int16
			stateInt int16
			ts       time.Time
			val      *float64
		)
		if err := rows.Scan(&key, &catInt, &stateInt, &ts, &val); err != nil {
			return nil, err
		}
		series, ok := byKey[key]
		if !ok {
			series = &model.SensorSeries{
				Key:      key,
				Category: model.SmallIntToCategory(catInt),
				State:    model.SmallIntToSensorState(stateInt),
			}
			byKey[key] = series
			keys = append(keys, key)
		}
		series.State = model.SmallIntToSensorState(stateInt)
		series.Latest = val
		series.Points = append(series.Points, model.SensorMetricPoint{Time: ts, Value: val})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := make([]model.SensorSeries, 0, len(keys))
	for _, k := range keys {
		out = append(out, *byKey[k])
	}
	return out, nil
}

func chooseBucketInterval(dur time.Duration) string {
	switch {
	case dur <= 30*time.Minute:
		return "15 seconds"
	case dur <= 2*time.Hour:
		return "30 seconds"
	case dur <= 6*time.Hour:
		return "2 minutes"
	case dur <= 24*time.Hour:
		return "5 minutes"
	case dur <= 7*24*time.Hour:
		return "30 minutes"
	default:
		return "2 hours"
	}
}

func nonNilTags(tags map[string]string) map[string]string {
	if tags == nil {
		return map[string]string{}
	}
	return tags
}

func toFloat32Ptr(v *float64) *float32 {
	if v == nil {
		return nil
	}
	f := float32(*v)
	return &f
}

func derefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func derefInt(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}
