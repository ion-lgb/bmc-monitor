package driver

import (
	"context"

	"github.com/ion-lgb/bmc-monitor/internal/model"
)

// CollectOutput 是单次硬件驱动采集返回的原始结果。
type CollectOutput struct {
	ProtocolUsed    string
	Status          string
	PowerState      string
	Collectors      map[string]string
	TotalPowerWatts *float64
	Sensors         []model.SensorReading
	Asset           *model.ServerAsset
	ErrorMessage    string
}

// Driver 定义统一的带外只读采集驱动接口（Redfish / go-ipmi / freeipmi / Mock / Auto Fallback）。
type Driver interface {
	Name() string
	Collect(ctx context.Context, target model.CollectorTarget, includeAsset bool) (*CollectOutput, error)
	CollectSEL(ctx context.Context, target model.CollectorTarget, sinceRecordID string) ([]model.SELEvent, error)
}

// Registry 根据主机的 protocol_mode 选择合适驱动，并内置多协议自动回退链。
type Registry struct {
	mock     Driver
	redfish  Driver
	goipmi   Driver
	freeipmi Driver
	auto     Driver
	ipmiAuto Driver
}

// NewRegistry 创建默认驱动注册表：
// - auto: Redfish 优先 -> go-ipmi 主采 -> freeipmi 兜底（兼容 authcap / 老旧 BMC）
// - ipmi_go: 纯 Go IPMI 主采 -> 异常时回退到 freeipmi
func NewRegistry() *Registry {
	rf := NewRedfishDriver()
	gi := NewGoIPMIDriver()
	fi := NewFreeIPMIDriver()
	return &Registry{
		mock:     NewMockDriver(),
		redfish:  rf,
		goipmi:   gi,
		freeipmi: fi,
		auto:     NewFallbackDriver(model.ProtocolAuto, rf, gi, fi),
		ipmiAuto: NewFallbackDriver(model.ProtocolIPMIGo, gi, fi),
	}
}

// Resolve 根据 protocol_mode 解析采集驱动。
func (r *Registry) Resolve(protocolMode string) Driver {
	switch protocolMode {
	case model.ProtocolMock:
		return r.mock
	case model.ProtocolRedfish:
		return r.redfish
	case model.ProtocolIPMIGo:
		return r.ipmiAuto
	case model.ProtocolIPMIFreeIPMI:
		return r.freeipmi
	case model.ProtocolAuto:
		return r.auto
	default:
		return r.auto
	}
}
