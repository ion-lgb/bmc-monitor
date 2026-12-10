package driver

import (
	"context"
	"fmt"
	"strings"

	"github.com/ion-lgb/bmc-monitor/internal/model"
)

// FallbackDriver 按优先级依次尝试多个驱动，实现「Redfish 优先 -> go-ipmi 主采 -> freeipmi 兜底」的无缝回退。
type FallbackDriver struct {
	name    string
	drivers []Driver
}

func NewFallbackDriver(name string, drivers ...Driver) *FallbackDriver {
	return &FallbackDriver{name: name, drivers: drivers}
}

func (f *FallbackDriver) Name() string {
	return f.name
}

func (f *FallbackDriver) Collect(ctx context.Context, target model.CollectorTarget, includeAsset bool) (*CollectOutput, error) {
	var attempts []string
	var lastOut *CollectOutput

	for _, drv := range f.drivers {
		out, err := drv.Collect(ctx, target, includeAsset)
		if err == nil && out != nil && (out.Status == model.StatusUp || out.Status == model.StatusPartial) {
			return out, nil
		}
		if err != nil {
			attempts = append(attempts, fmt.Sprintf("%s: %v", drv.Name(), err))
		} else if out != nil {
			lastOut = out
			attempts = append(attempts, fmt.Sprintf("%s: %s", drv.Name(), out.ErrorMessage))
		}
	}

	if lastOut != nil {
		lastOut.ErrorMessage = "所有驱动均失败（" + strings.Join(attempts, " | ") + "）"
		return lastOut, nil
	}
	return &CollectOutput{
		ProtocolUsed: f.name,
		Status:       model.StatusDown,
		PowerState:   model.PowerUnknown,
		ErrorMessage: "所有驱动均失败（" + strings.Join(attempts, " | ") + "）",
	}, nil
}

func (f *FallbackDriver) CollectSEL(ctx context.Context, target model.CollectorTarget, sinceRecordID string) ([]model.SELEvent, error) {
	var errs []string
	for _, drv := range f.drivers {
		events, err := drv.CollectSEL(ctx, target, sinceRecordID)
		if err == nil {
			return events, nil
		}
		errs = append(errs, fmt.Sprintf("%s: %v", drv.Name(), err))
	}
	return nil, fmt.Errorf("所有驱动读取 SEL 均失败: %s", strings.Join(errs, " | "))
}
