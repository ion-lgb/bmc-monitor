-- bmc-monitor v2 基础表结构与 TimescaleDB Hypertables

CREATE EXTENSION IF NOT EXISTS timescaledb;
CREATE EXTENSION IF NOT EXISTS pgcrypto;

-- --------------------------------------------------------------------------
-- 1. 机房、机柜与采集网段拓扑
-- --------------------------------------------------------------------------

CREATE TABLE IF NOT EXISTS sites (
    id                    UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name                  TEXT NOT NULL UNIQUE,
    region                TEXT NOT NULL DEFAULT '',
    electricity_price_kwh DOUBLE PRECISION NOT NULL DEFAULT 0.85,
    carbon_factor_kg_kwh  DOUBLE PRECISION NOT NULL DEFAULT 0.58,
    created_at            TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS racks (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    site_id            UUID NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
    name               TEXT NOT NULL,
    total_u            INT NOT NULL DEFAULT 42,
    power_budget_watts DOUBLE PRECISION NOT NULL DEFAULT 6000,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (site_id, name)
);

CREATE TABLE IF NOT EXISTS zones (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    site_id             UUID NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
    name                TEXT NOT NULL UNIQUE,
    token_hash          TEXT NOT NULL DEFAULT '',
    scrape_interval_sec INT NOT NULL DEFAULT 15,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- --------------------------------------------------------------------------
-- 2. 服务器清单、加密凭据、资产与热态快照
-- --------------------------------------------------------------------------

CREATE TABLE IF NOT EXISTS servers (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    zone_id            UUID NOT NULL REFERENCES zones(id) ON DELETE RESTRICT,
    rack_id            UUID REFERENCES racks(id) ON DELETE SET NULL,
    u_pos              INT,
    hostname           TEXT NOT NULL DEFAULT '',
    bmc_ip             TEXT NOT NULL UNIQUE,
    protocol_mode      TEXT NOT NULL DEFAULT 'auto',
    ipmi_driver        TEXT NOT NULL DEFAULT 'LAN_2_0',
    ipmi_privilege     TEXT NOT NULL DEFAULT 'administrator',
    authcap            BOOLEAN NOT NULL DEFAULT TRUE,
    enabled_collectors TEXT[] NOT NULL DEFAULT ARRAY['ipmi', 'dcmi', 'bmc', 'chassis'],
    tags               JSONB NOT NULL DEFAULT '{}'::jsonb,
    enabled            BOOLEAN NOT NULL DEFAULT TRUE,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_servers_zone ON servers (zone_id);
CREATE INDEX IF NOT EXISTS idx_servers_rack ON servers (rack_id);

CREATE TABLE IF NOT EXISTS server_credentials (
    server_id           UUID PRIMARY KEY REFERENCES servers(id) ON DELETE CASCADE,
    username            TEXT NOT NULL,
    password_ciphertext TEXT NOT NULL,
    key_version         INT NOT NULL DEFAULT 1,
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS server_assets (
    server_id       UUID PRIMARY KEY REFERENCES servers(id) ON DELETE CASCADE,
    vendor          TEXT NOT NULL DEFAULT '',
    model           TEXT NOT NULL DEFAULT '',
    serial_number   TEXT NOT NULL DEFAULT '',
    bmc_firmware    TEXT NOT NULL DEFAULT '',
    bios_version    TEXT NOT NULL DEFAULT '',
    cpu_model       TEXT NOT NULL DEFAULT '',
    cpu_count       INT NOT NULL DEFAULT 0,
    memory_total_gb INT NOT NULL DEFAULT 0,
    gpu_count       INT NOT NULL DEFAULT 0,
    hardware_detail JSONB NOT NULL DEFAULT '{}'::jsonb,
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS server_live_state (
    server_id             UUID PRIMARY KEY REFERENCES servers(id) ON DELETE CASCADE,
    status                TEXT NOT NULL DEFAULT 'unknown',
    power_state           TEXT NOT NULL DEFAULT 'unknown',
    protocol_used         TEXT NOT NULL DEFAULT '',
    last_seen_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    scrape_duration_ms    INT NOT NULL DEFAULT 0,
    total_power_watts     DOUBLE PRECISION,
    inlet_temp_c          DOUBLE PRECISION,
    outlet_temp_c         DOUBLE PRECISION,
    max_cpu_temp_c        DOUBLE PRECISION,
    max_gpu_temp_c        DOUBLE PRECISION,
    psu_efficiency_pct    DOUBLE PRECISION,
    abnormal_sensor_count INT NOT NULL DEFAULT 0,
    last_error            TEXT NOT NULL DEFAULT ''
);

-- --------------------------------------------------------------------------
-- 3. SEL 事件日志、告警、用户与审计（预置完整 schema，供 Phase 2/3 直接使用）
-- --------------------------------------------------------------------------

CREATE TABLE IF NOT EXISTS sel_events (
    id          BIGSERIAL PRIMARY KEY,
    server_id   UUID NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
    record_id   TEXT NOT NULL,
    occurred_at TIMESTAMPTZ NOT NULL,
    severity    TEXT NOT NULL DEFAULT 'info',
    sensor_type TEXT NOT NULL DEFAULT '',
    message     TEXT NOT NULL,
    raw_json    JSONB NOT NULL DEFAULT '{}'::jsonb,
    UNIQUE (server_id, record_id, occurred_at)
);
CREATE INDEX IF NOT EXISTS idx_sel_events_server_time ON sel_events (server_id, occurred_at DESC);

CREATE TABLE IF NOT EXISTS notification_channels (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name              TEXT NOT NULL UNIQUE,
    type              TEXT NOT NULL,
    config_ciphertext TEXT NOT NULL,
    enabled           BOOLEAN NOT NULL DEFAULT TRUE,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS alert_rules (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name             TEXT NOT NULL UNIQUE,
    metric_type      TEXT NOT NULL,
    condition_expr   TEXT NOT NULL,
    threshold        DOUBLE PRECISION NOT NULL DEFAULT 0,
    for_duration_sec INT NOT NULL DEFAULT 180,
    severity         TEXT NOT NULL DEFAULT 'warning',
    scope_filter     JSONB NOT NULL DEFAULT '{}'::jsonb,
    channel_ids      UUID[] NOT NULL DEFAULT ARRAY[]::UUID[],
    enabled          BOOLEAN NOT NULL DEFAULT TRUE,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS alert_silences (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    matchers   JSONB NOT NULL DEFAULT '{}'::jsonb,
    starts_at  TIMESTAMPTZ NOT NULL,
    ends_at    TIMESTAMPTZ NOT NULL,
    comment    TEXT NOT NULL DEFAULT '',
    created_by TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS alert_events (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    fingerprint      TEXT NOT NULL,
    rule_id          UUID REFERENCES alert_rules(id) ON DELETE SET NULL,
    server_id        UUID REFERENCES servers(id) ON DELETE CASCADE,
    status           TEXT NOT NULL DEFAULT 'firing',
    started_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    resolved_at      TIMESTAMPTZ,
    last_notified_at TIMESTAMPTZ,
    value            DOUBLE PRECISION,
    summary          TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_alert_events_status ON alert_events (status, started_at DESC);

CREATE TABLE IF NOT EXISTS users (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    username      TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    role          TEXT NOT NULL DEFAULT 'viewer',
    enabled       BOOLEAN NOT NULL DEFAULT TRUE,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS share_tokens (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name       TEXT NOT NULL,
    token_hash TEXT NOT NULL UNIQUE,
    site_id    UUID REFERENCES sites(id) ON DELETE CASCADE,
    expires_at TIMESTAMPTZ,
    created_by TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS audit_logs (
    id         BIGSERIAL PRIMARY KEY,
    actor      TEXT NOT NULL,
    action     TEXT NOT NULL,
    target     TEXT NOT NULL DEFAULT '',
    detail     JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- --------------------------------------------------------------------------
-- 4. 时序 Hypertables（TimescaleDB）
-- --------------------------------------------------------------------------

CREATE TABLE IF NOT EXISTS host_metrics (
    time                  TIMESTAMPTZ NOT NULL,
    server_id             UUID NOT NULL,
    scrape_status         SMALLINT NOT NULL,
    power_state           SMALLINT NOT NULL,
    scrape_duration_ms    INT NOT NULL DEFAULT 0,
    sample_interval_sec   SMALLINT NOT NULL DEFAULT 15,
    total_power_watts     REAL,
    inlet_temp_c          REAL,
    outlet_temp_c         REAL,
    max_cpu_temp_c        REAL,
    max_gpu_temp_c        REAL,
    psu_efficiency_pct    REAL,
    abnormal_sensor_count SMALLINT NOT NULL DEFAULT 0
);
SELECT create_hypertable('host_metrics', 'time', chunk_time_interval => INTERVAL '1 day', if_not_exists => TRUE);
CREATE INDEX IF NOT EXISTS idx_host_metrics_server_time ON host_metrics (server_id, time DESC);

CREATE TABLE IF NOT EXISTS sensor_metrics (
    time       TIMESTAMPTZ NOT NULL,
    server_id  UUID NOT NULL,
    sensor_key TEXT NOT NULL,
    category   SMALLINT NOT NULL,
    value      REAL,
    state      SMALLINT NOT NULL
);
SELECT create_hypertable('sensor_metrics', 'time', chunk_time_interval => INTERVAL '1 day', if_not_exists => TRUE);
CREATE INDEX IF NOT EXISTS idx_sensor_metrics_server_key_time ON sensor_metrics (server_id, sensor_key, time DESC);

-- --------------------------------------------------------------------------
-- 5. 默认初始拓扑（确保首次启动开箱可用）
-- --------------------------------------------------------------------------

INSERT INTO sites (name, region, electricity_price_kwh, carbon_factor_kg_kwh)
VALUES ('默认机房', '本地', 0.85, 0.58)
ON CONFLICT (name) DO NOTHING;

INSERT INTO racks (site_id, name, total_u, power_budget_watts)
SELECT id, 'A01', 42, 8000 FROM sites WHERE name = '默认机房'
ON CONFLICT (site_id, name) DO NOTHING;

INSERT INTO zones (site_id, name, scrape_interval_sec)
SELECT id, 'default-zone', 15 FROM sites WHERE name = '默认机房'
ON CONFLICT (name) DO NOTHING;
