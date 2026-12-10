export interface Site {
  id: string;
  name: string;
  region: string;
  electricity_price_kwh: number;
  carbon_factor_kg_kwh: number;
}

export interface Rack {
  id: string;
  site_id: string;
  name: string;
  total_u: number;
  power_budget_watts: number;
}

export interface Zone {
  id: string;
  site_id: string;
  name: string;
  scrape_interval_sec: number;
}

export interface ServerLiveState {
  server_id: string;
  status: "up" | "partial" | "down" | "unknown";
  power_state: "on" | "off" | "unknown";
  protocol_used: string;
  last_seen_at: string;
  scrape_duration_ms: number;
  total_power_watts: number | null;
  inlet_temp_c: number | null;
  outlet_temp_c: number | null;
  max_cpu_temp_c: number | null;
  max_gpu_temp_c: number | null;
  psu_efficiency_pct: number | null;
  abnormal_sensor_count: number;
  last_error: string;
}

export interface ServerAsset {
  server_id: string;
  vendor: string;
  model: string;
  serial_number: string;
  bmc_firmware: string;
  bios_version: string;
  cpu_model: string;
  cpu_count: number;
  memory_total_gb: number;
  gpu_count: number;
  hardware_detail?: Record<string, unknown>;
  updated_at: string;
}

export interface ServerItem {
  id: string;
  zone_id: string;
  zone_name: string;
  site_id: string;
  site_name: string;
  rack_id?: string | null;
  rack_name?: string;
  u_pos?: number | null;
  hostname: string;
  bmc_ip: string;
  username: string;
  protocol_mode: string;
  ipmi_driver: string;
  ipmi_privilege: string;
  authcap: boolean;
  enabled_collectors: string[];
  tags: Record<string, string>;
  enabled: boolean;
  live?: ServerLiveState | null;
  asset?: ServerAsset | null;
}

export interface OverviewSummary {
  total_servers: number;
  online_servers: number;
  partial_servers: number;
  down_servers: number;
  unknown_servers: number;
  powered_on_servers: number;
  total_power_watts: number;
  energy_kwh: number;
  estimated_cost: number;
  carbon_kg: number;
  avg_psu_efficiency_pct: number | null;
  min_inlet_temp_c: number | null;
  avg_delta_t_c: number | null;
  max_cpu_temp_c: number | null;
  max_gpu_temp_c: number | null;
  total_cpus: number;
  total_gpus: number;
  abnormal_sensor_total: number;
  range_label: string;
  electricity_price_kwh: number;
  carbon_factor_kg_kwh: number;
}

export interface PowerSeriesPoint {
  time: string;
  total_power_watts: number;
  active_servers: number;
  avg_inlet_temp_c: number | null;
}

export interface HostMetricPoint {
  time: string;
  total_power_watts: number | null;
  inlet_temp_c: number | null;
  outlet_temp_c: number | null;
  max_cpu_temp_c: number | null;
  max_gpu_temp_c: number | null;
}

export interface SensorSeries {
  key: string;
  category: string;
  state: "ok" | "warning" | "critical" | "na";
  latest: number | null;
  points: Array<{ time: string; value: number | null }>;
}

export interface CollectorHeartbeat {
  collector_id: string;
  zone: string;
  version: string;
  assigned_count: number;
  total_zone_count: number;
  last_beat_at: string;
}

export interface ProbeResponse {
  ok: boolean;
  protocol_used: string;
  status: string;
  power_state: string;
  duration_ms: number;
  collectors?: Record<string, string>;
  sensor_count: number;
  message: string;
  asset?: ServerAsset | null;
}

export interface SELEvent {
  id: number;
  server_id: string;
  record_id: string;
  occurred_at: string;
  severity: "info" | "warning" | "critical";
  sensor_type: string;
  message: string;
  raw_json?: Record<string, unknown>;
}

export interface RackView extends Rack {
  site_name: string;
  server_count: number;
  online_count: number;
  partial_count: number;
  down_count: number;
  total_power_watts: number;
  power_util_pct: number;
  max_cpu_temp_c: number | null;
  min_inlet_temp_c: number | null;
  servers: ServerItem[];
}

export interface BatchImportResult {
  created: number;
  failed: number;
  errors?: Array<{ index: number; bmc_ip: string; error: string }>;
}

