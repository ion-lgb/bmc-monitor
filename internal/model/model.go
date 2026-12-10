package model

import (
	"time"

	"github.com/google/uuid"
)

// 采集状态枚举
const (
	StatusUnknown = "unknown"
	StatusDown    = "down"
	StatusPartial = "partial"
	StatusUp      = "up"
)

// 电源状态枚举
const (
	PowerUnknown = "unknown"
	PowerOff     = "off"
	PowerOn      = "on"
)

// 协议模式枚举
const (
	ProtocolAuto         = "auto"
	ProtocolRedfish      = "redfish"
	ProtocolIPMIGo       = "ipmi_go"
	ProtocolIPMIFreeIPMI = "ipmi_freeipmi"
	ProtocolMock         = "mock"
)

// 传感器分类枚举
const (
	CategoryTemperature = "temperature"
	CategoryFan         = "fan"
	CategoryVoltage     = "voltage"
	CategoryPower       = "power"
	CategoryDiscrete    = "discrete"
)

// 传感器状态枚举
const (
	SensorStateOK       = "ok"
	SensorStateWarning  = "warning"
	SensorStateCritical = "critical"
	SensorStateNA       = "na"
)

// StatusToSmallInt 将采集状态映射为 TimescaleDB 存储的 smallint。
func StatusToSmallInt(s string) int16 {
	switch s {
	case StatusUp:
		return 2
	case StatusPartial:
		return 1
	case StatusDown:
		return 0
	default:
		return -1
	}
}

// SmallIntToStatus 将数据库 smallint 还原为采集状态字符串。
func SmallIntToStatus(v int16) string {
	switch v {
	case 2:
		return StatusUp
	case 1:
		return StatusPartial
	case 0:
		return StatusDown
	default:
		return StatusUnknown
	}
}

// PowerToSmallInt 将电源状态映射为 smallint。
func PowerToSmallInt(p string) int16 {
	switch p {
	case PowerOn:
		return 1
	case PowerOff:
		return 0
	default:
		return 2
	}
}

// SmallIntToPower 将 smallint 还原为电源状态字符串。
func SmallIntToPower(v int16) string {
	switch v {
	case 1:
		return PowerOn
	case 0:
		return PowerOff
	default:
		return PowerUnknown
	}
}

// CategoryToSmallInt 将传感器分类映射为 smallint。
func CategoryToSmallInt(c string) int16 {
	switch c {
	case CategoryTemperature:
		return 1
	case CategoryFan:
		return 2
	case CategoryVoltage:
		return 3
	case CategoryPower:
		return 4
	case CategoryDiscrete:
		return 5
	default:
		return 0
	}
}

// SmallIntToCategory 将 smallint 还原为传感器分类。
func SmallIntToCategory(v int16) string {
	switch v {
	case 1:
		return CategoryTemperature
	case 2:
		return CategoryFan
	case 3:
		return CategoryVoltage
	case 4:
		return CategoryPower
	case 5:
		return CategoryDiscrete
	default:
		return "other"
	}
}

// SensorStateToSmallInt 将传感器状态映射为 smallint。
func SensorStateToSmallInt(s string) int16 {
	switch s {
	case SensorStateOK:
		return 0
	case SensorStateWarning:
		return 1
	case SensorStateCritical:
		return 2
	default:
		return 3
	}
}

// SmallIntToSensorState 将 smallint 还原为传感器状态。
func SmallIntToSensorState(v int16) string {
	switch v {
	case 0:
		return SensorStateOK
	case 1:
		return SensorStateWarning
	case 2:
		return SensorStateCritical
	default:
		return SensorStateNA
	}
}

// Site 表示一个物理机房，承载电价与碳排放系数配置。
type Site struct {
	ID                  uuid.UUID `json:"id"`
	Name                string    `json:"name"`
	Region              string    `json:"region"`
	ElectricityPriceKWh float64   `json:"electricity_price_kwh"`
	CarbonFactorKgKWh   float64   `json:"carbon_factor_kg_kwh"`
	CreatedAt           time.Time `json:"created_at"`
}

// Rack 表示机房内的一个机柜。
type Rack struct {
	ID               uuid.UUID `json:"id"`
	SiteID           uuid.UUID `json:"site_id"`
	Name             string    `json:"name"`
	TotalU           int       `json:"total_u"`
	PowerBudgetWatts float64   `json:"power_budget_watts"`
	CreatedAt        time.Time `json:"created_at"`
}

// Zone 表示一个隔离带外采集网段（对应一组 bmc-collector 实例）。
type Zone struct {
	ID                uuid.UUID `json:"id"`
	SiteID            uuid.UUID `json:"site_id"`
	Name              string    `json:"name"`
	ScrapeIntervalSec int       `json:"scrape_interval_sec"`
	CreatedAt         time.Time `json:"created_at"`
}

// Server 表示一台被管服务器的元信息（不含明文密码）。
type Server struct {
	ID                uuid.UUID         `json:"id"`
	ZoneID            uuid.UUID         `json:"zone_id"`
	ZoneName          string            `json:"zone_name,omitempty"`
	SiteID            uuid.UUID         `json:"site_id,omitempty"`
	SiteName          string            `json:"site_name,omitempty"`
	RackID            *uuid.UUID        `json:"rack_id,omitempty"`
	RackName          string            `json:"rack_name,omitempty"`
	UPos              *int              `json:"u_pos,omitempty"`
	Hostname          string            `json:"hostname"`
	BMCIP             string            `json:"bmc_ip"`
	Username          string            `json:"username"`
	ProtocolMode      string            `json:"protocol_mode"`
	IPMIDriver        string            `json:"ipmi_driver"`
	IPMIPrivilege     string            `json:"ipmi_privilege"`
	Authcap           bool              `json:"authcap"`
	EnabledCollectors []string          `json:"enabled_collectors"`
	Tags              map[string]string `json:"tags"`
	Enabled           bool              `json:"enabled"`
	CreatedAt         time.Time         `json:"created_at"`
	UpdatedAt         time.Time         `json:"updated_at"`

	// 关联的热态与资产快照（列表/详情接口拼装返回）
	Live  *ServerLiveState `json:"live,omitempty"`
	Asset *ServerAsset     `json:"asset,omitempty"`
}

// CollectorTarget 是下发给 bmc-collector 驻留内存的采集目标（含解密后的凭据）。
type CollectorTarget struct {
	ServerID          uuid.UUID `json:"server_id"`
	Zone              string    `json:"zone"`
	Hostname          string    `json:"hostname"`
	BMCIP             string    `json:"bmc_ip"`
	Username          string    `json:"username"`
	Password          string    `json:"password"`
	ProtocolMode      string    `json:"protocol_mode"`
	IPMIDriver        string    `json:"ipmi_driver"`
	IPMIPrivilege     string    `json:"ipmi_privilege"`
	Authcap           bool      `json:"authcap"`
	EnabledCollectors []string  `json:"enabled_collectors"`
	ScrapeIntervalSec int       `json:"scrape_interval_sec"`
}

// ServerAsset 表示通过 FRU / Redfish 发现的硬件资产信息。
type ServerAsset struct {
	ServerID       uuid.UUID      `json:"server_id"`
	Vendor         string         `json:"vendor"`
	Model          string         `json:"model"`
	SerialNumber   string         `json:"serial_number"`
	BMCFirmware    string         `json:"bmc_firmware"`
	BIOSVersion    string         `json:"bios_version"`
	CPUModel       string         `json:"cpu_model"`
	CPUCount       int            `json:"cpu_count"`
	MemoryTotalGB  int            `json:"memory_total_gb"`
	GPUCount       int            `json:"gpu_count"`
	HardwareDetail map[string]any `json:"hardware_detail,omitempty"`
	UpdatedAt      time.Time      `json:"updated_at"`
}

// ServerLiveState 表示单机热态快照，供总览页毫秒级读取。
type ServerLiveState struct {
	ServerID            uuid.UUID `json:"server_id"`
	Status              string    `json:"status"`
	PowerState          string    `json:"power_state"`
	ProtocolUsed        string    `json:"protocol_used"`
	LastSeenAt          time.Time `json:"last_seen_at"`
	ScrapeDurationMs    int       `json:"scrape_duration_ms"`
	TotalPowerWatts     *float64  `json:"total_power_watts"`
	InletTempC          *float64  `json:"inlet_temp_c"`
	OutletTempC         *float64  `json:"outlet_temp_c"`
	MaxCPUTempC         *float64  `json:"max_cpu_temp_c"`
	MaxGPUTempC         *float64  `json:"max_gpu_temp_c"`
	PSUEfficiencyPct    *float64  `json:"psu_efficiency_pct"`
	AbnormalSensorCount int       `json:"abnormal_sensor_count"`
	LastError           string    `json:"last_error"`
}

// SensorReading 表示单个传感器的规范化读数。
type SensorReading struct {
	Key            string   `json:"key"`
	Name           string   `json:"name"`
	Category       string   `json:"category"`
	Subsystem      string   `json:"subsystem"`
	Value          *float64 `json:"value"`
	Unit           string   `json:"unit"`
	State          string   `json:"state"`
	IsThresholdRef bool     `json:"is_threshold_ref"`
}

// ScrapeInfo 表示本轮采集的执行元数据。
type ScrapeInfo struct {
	Status     string            `json:"status"`
	DurationMs int               `json:"duration_ms"`
	PowerState string            `json:"power_state"`
	Collectors map[string]string `json:"collectors,omitempty"`
	Error      string            `json:"error,omitempty"`
}

// HostSummary 是 Collector 规范化层计算好的主机级摘要。
type HostSummary struct {
	TotalPowerWatts     *float64 `json:"total_power_watts"`
	InletTempC          *float64 `json:"inlet_temp_c"`
	OutletTempC         *float64 `json:"outlet_temp_c"`
	MaxCPUTempC         *float64 `json:"max_cpu_temp_c"`
	MaxGPUTempC         *float64 `json:"max_gpu_temp_c"`
	PSUEfficiencyPct    *float64 `json:"psu_efficiency_pct"`
	CPUCount            int      `json:"cpu_count"`
	GPUCount            int      `json:"gpu_count"`
	AbnormalSensorCount int      `json:"abnormal_sensor_count"`
}

// TelemetryBatch 是 Collector 发布到 NATS JetStream (TELEMETRY) 的标准消息体。
type TelemetryBatch struct {
	SchemaVersion     int             `json:"schema_version"`
	CollectedAt       time.Time       `json:"collected_at"`
	CollectorID       string          `json:"collector_id"`
	Zone              string          `json:"zone"`
	ServerID          uuid.UUID       `json:"server_id"`
	BMCIP             string          `json:"bmc_ip"`
	ProtocolUsed      string          `json:"protocol_used"`
	SampleIntervalSec int             `json:"sample_interval_sec"`
	Scrape            ScrapeInfo      `json:"scrape"`
	Summary           HostSummary     `json:"summary"`
	Sensors           []SensorReading `json:"sensors"`
	Asset             *ServerAsset    `json:"asset,omitempty"`
}

// CollectorHeartbeat 保存在 NATS KV 中，用于分片成员感知与前端健康展示。
type CollectorHeartbeat struct {
	CollectorID  string    `json:"collector_id"`
	Zone         string    `json:"zone"`
	Version      string    `json:"version"`
	AssignedCnt  int       `json:"assigned_count"`
	TotalZoneCnt int       `json:"total_zone_count"`
	LastBeatAt   time.Time `json:"last_beat_at"`
}

// ProbeRequest 是 API 通过 NATS RPC 发往目标 Zone Collector 的即时探测请求。
type ProbeRequest struct {
	Zone              string   `json:"zone"`
	BMCIP             string   `json:"bmc_ip"`
	Username          string   `json:"username"`
	Password          string   `json:"password"`
	ProtocolMode      string   `json:"protocol_mode"`
	IPMIDriver        string   `json:"ipmi_driver"`
	IPMIPrivilege     string   `json:"ipmi_privilege"`
	Authcap           bool     `json:"authcap"`
	EnabledCollectors []string `json:"enabled_collectors"`
}

// ProbeResponse 是即时探测结果，用于在页面实时反馈连通性与排查方向。
type ProbeResponse struct {
	OK           bool              `json:"ok"`
	ProtocolUsed string            `json:"protocol_used"`
	Status       string            `json:"status"`
	PowerState   string            `json:"power_state"`
	DurationMs   int               `json:"duration_ms"`
	Collectors   map[string]string `json:"collectors,omitempty"`
	SensorCount  int               `json:"sensor_count"`
	Message      string            `json:"message"`
	Asset        *ServerAsset      `json:"asset,omitempty"`
}

// OverviewSummary 是机房总览顶部 KPI 数据。
type OverviewSummary struct {
	TotalServers         int      `json:"total_servers"`
	OnlineServers        int      `json:"online_servers"`
	PartialServers       int      `json:"partial_servers"`
	DownServers          int      `json:"down_servers"`
	UnknownServers       int      `json:"unknown_servers"`
	PoweredOnServers     int      `json:"powered_on_servers"`
	TotalPowerWatts      float64  `json:"total_power_watts"`
	EnergyKWh            float64  `json:"energy_kwh"`
	EstimatedCost        float64  `json:"estimated_cost"`
	CarbonKg             float64  `json:"carbon_kg"`
	AvgPSUEfficiencyPct  *float64 `json:"avg_psu_efficiency_pct"`
	MinInletTempC        *float64 `json:"min_inlet_temp_c"`
	AvgDeltaTC           *float64 `json:"avg_delta_t_c"`
	MaxCPUTempC          *float64 `json:"max_cpu_temp_c"`
	MaxGPUTempC          *float64 `json:"max_gpu_temp_c"`
	TotalCPUs            int      `json:"total_cpus"`
	TotalGPUs            int      `json:"total_gpus"`
	AbnormalSensorTotal  int      `json:"abnormal_sensor_total"`
	RangeLabel           string   `json:"range_label"`
	ElectricityPriceKWh  float64  `json:"electricity_price_kwh"`
	CarbonFactorKgKWh    float64  `json:"carbon_factor_kg_kwh"`
}

// PowerSeriesPoint 表示总览页功耗趋势的时间点。
type PowerSeriesPoint struct {
	Time            time.Time `json:"time"`
	TotalPowerWatts float64   `json:"total_power_watts"`
	ActiveServers   int       `json:"active_servers"`
	AvgInletTempC   *float64  `json:"avg_inlet_temp_c"`
}

// HostMetricPoint 表示单机详情页的时间序列数据点。
type HostMetricPoint struct {
	Time            time.Time `json:"time"`
	TotalPowerWatts *float64  `json:"total_power_watts"`
	InletTempC      *float64  `json:"inlet_temp_c"`
	OutletTempC     *float64  `json:"outlet_temp_c"`
	MaxCPUTempC     *float64  `json:"max_cpu_temp_c"`
	MaxGPUTempC     *float64  `json:"max_gpu_temp_c"`
}

// SensorSeries 表示单机某传感器的最新值与历史曲线。
type SensorSeries struct {
	Key      string              `json:"key"`
	Category string              `json:"category"`
	State    string              `json:"state"`
	Latest   *float64            `json:"latest"`
	Points   []SensorMetricPoint `json:"points"`
}

// SensorMetricPoint 是单个传感器的时序点。
type SensorMetricPoint struct {
	Time  time.Time `json:"time"`
	Value *float64  `json:"value"`
}

// SELEvent 表示单条 BMC 系统事件日志（System Event Log）。
type SELEvent struct {
	ID         int64          `json:"id,omitempty"`
	ServerID   uuid.UUID      `json:"server_id"`
	RecordID   string         `json:"record_id"`
	OccurredAt time.Time      `json:"occurred_at"`
	Severity   string         `json:"severity"` // info / warning / critical
	SensorType string         `json:"sensor_type"`
	Message    string         `json:"message"`
	RawJSON    map[string]any `json:"raw_json,omitempty"`
}

// SELBatch 是 Collector 发布到 NATS JetStream (SEL) 的增量事件批次。
type SELBatch struct {
	SchemaVersion int        `json:"schema_version"`
	CollectedAt   time.Time  `json:"collected_at"`
	CollectorID   string     `json:"collector_id"`
	Zone          string     `json:"zone"`
	ServerID      uuid.UUID  `json:"server_id"`
	BMCIP         string     `json:"bmc_ip"`
	Events        []SELEvent `json:"events"`
}

// RackView 是机柜可视化视图聚合模型，包含机柜功耗负载、热力状态与 U 位服务器列表。
type RackView struct {
	Rack
	SiteName        string   `json:"site_name"`
	ServerCount     int      `json:"server_count"`
	OnlineCount     int      `json:"online_count"`
	PartialCount    int      `json:"partial_count"`
	DownCount       int      `json:"down_count"`
	TotalPowerWatts float64  `json:"total_power_watts"`
	PowerUtilPct    float64  `json:"power_util_pct"`
	MaxCPUTempC     *float64 `json:"max_cpu_temp_c"`
	MinInletTempC   *float64 `json:"min_inlet_temp_c"`
	Servers         []Server `json:"servers"`
}

// BatchImportError 描述批量纳管失败的单条记录。
type BatchImportError struct {
	Index int    `json:"index"`
	BMCIP string `json:"bmc_ip"`
	Error string `json:"error"`
}

// BatchImportResult 描述批量纳管结果。
type BatchImportResult struct {
	Created int                `json:"created"`
	Failed  int                `json:"failed"`
	Errors  []BatchImportError `json:"errors,omitempty"`
}

