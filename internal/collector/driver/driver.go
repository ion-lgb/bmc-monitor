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

// Driver 定义统一的带外采集驱动接口（Phase 1 提供 Mock + freeipmi，Phase 2 扩展 Redfish + go-ipmi）。
type Driver interface {
	Name() string
	Collect(ctx context.Context, target model.CollectorTarget, includeAsset bool) (*CollectOutput, error)
}

// Registry 根据主机的 protocol_mode 选择合适驱动，并支持自动回退。
type Registry struct {
	mock     Driver
	freeipmi Driver
}

// NewRegistry 创建默认驱动注册表。
func NewRegistry() *Registry {
	return &Registry{
		mock:     NewMockDriver(),
		freeipmi: NewFreeIPMIDriver(),
	}
}

// Resolve 根据 protocol_mode 解析采集驱动。
func (r *Registry) Resolve(protocolMode string) Driver {
	switch protocolMode {
	case model.ProtocolMock:
		return r.mock
	case model.ProtocolIPMIFreeIPMI, model.ProtocolAuto, model.ProtocolIPMIGo, model.ProtocolRedfish:
		// Phase 1: 真实采集统一经由经过实战检验的 freeipmi 驱动；Phase 2 将在 auto/redfish 路径前置 Redfish + go-ipmi。
		return r.freeipmi
	default:
		return r.freeipmi
	}
}
