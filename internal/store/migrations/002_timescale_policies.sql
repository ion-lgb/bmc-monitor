-- TimescaleDB 连续聚合、压缩与保留策略（每条语句需在事务外单独执行）

CREATE MATERIALIZED VIEW IF NOT EXISTS host_metrics_1m
WITH (timescaledb.continuous) AS
SELECT
    time_bucket('1 minute', time) AS bucket,
    server_id,
    AVG(total_power_watts) AS avg_power_watts,
    MAX(total_power_watts) AS max_power_watts,
    SUM(COALESCE(total_power_watts, 0) * sample_interval_sec) / 3600.0 AS energy_wh,
    AVG(inlet_temp_c) AS avg_inlet_temp_c,
    AVG(outlet_temp_c) AS avg_outlet_temp_c,
    MAX(max_cpu_temp_c) AS max_cpu_temp_c,
    MAX(max_gpu_temp_c) AS max_gpu_temp_c,
    AVG(psu_efficiency_pct) AS avg_psu_efficiency_pct
FROM host_metrics
GROUP BY bucket, server_id
WITH NO DATA;

CREATE MATERIALIZED VIEW IF NOT EXISTS host_metrics_1h
WITH (timescaledb.continuous) AS
SELECT
    time_bucket('1 hour', time) AS bucket,
    server_id,
    AVG(total_power_watts) AS avg_power_watts,
    MAX(total_power_watts) AS max_power_watts,
    SUM(COALESCE(total_power_watts, 0) * sample_interval_sec) / 3600.0 AS energy_wh,
    AVG(inlet_temp_c) AS avg_inlet_temp_c,
    AVG(outlet_temp_c) AS avg_outlet_temp_c,
    MAX(max_cpu_temp_c) AS max_cpu_temp_c,
    MAX(max_gpu_temp_c) AS max_gpu_temp_c,
    AVG(psu_efficiency_pct) AS avg_psu_efficiency_pct
FROM host_metrics
GROUP BY bucket, server_id
WITH NO DATA;

ALTER MATERIALIZED VIEW host_metrics_1m SET (timescaledb.materialized_only = false);
ALTER MATERIALIZED VIEW host_metrics_1h SET (timescaledb.materialized_only = false);

SELECT add_continuous_aggregate_policy('host_metrics_1m',
    start_offset => INTERVAL '2 hours',
    end_offset => INTERVAL '1 minute',
    schedule_interval => INTERVAL '1 minute',
    if_not_exists => TRUE);

SELECT add_continuous_aggregate_policy('host_metrics_1h',
    start_offset => INTERVAL '6 hours',
    end_offset => INTERVAL '1 hour',
    schedule_interval => INTERVAL '15 minutes',
    if_not_exists => TRUE);

ALTER TABLE host_metrics SET (
    timescaledb.compress,
    timescaledb.compress_segmentby = 'server_id'
);

ALTER TABLE sensor_metrics SET (
    timescaledb.compress,
    timescaledb.compress_segmentby = 'server_id, sensor_key'
);

SELECT add_compression_policy('host_metrics', INTERVAL '2 days', if_not_exists => TRUE);
SELECT add_compression_policy('sensor_metrics', INTERVAL '2 days', if_not_exists => TRUE);
SELECT add_retention_policy('host_metrics', INTERVAL '14 days', if_not_exists => TRUE);
SELECT add_retention_policy('sensor_metrics', INTERVAL '14 days', if_not_exists => TRUE);
