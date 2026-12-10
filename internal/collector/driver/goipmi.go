package driver

import (
	"bytes"
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	ipmi "github.com/bougou/go-ipmi/pkg/client"
	"github.com/bougou/go-ipmi/pkg/types"

	"github.com/ion-lgb/bmc-monitor/internal/model"
)

// GoIPMIDriver 使用纯 Go 库 bougou/go-ipmi 直接与 BMC 通信（UDP 623），
// 零子进程开销，适合单 Collector 高并发采集数百至上千台服务器。
type GoIPMIDriver struct {
	timeout time.Duration
}

func NewGoIPMIDriver() *GoIPMIDriver {
	return &GoIPMIDriver{timeout: 5 * time.Second}
}

func (g *GoIPMIDriver) Name() string {
	return model.ProtocolIPMIGo
}

func (g *GoIPMIDriver) openClient(ctx context.Context, target model.CollectorTarget) (*ipmi.Client, error) {
	c, err := ipmi.NewClient(target.BMCIP, 623, target.Username, target.Password)
	if err != nil {
		return nil, err
	}
	intf := ipmi.InterfaceLanplus
	if strings.EqualFold(target.IPMIDriver, "LAN") {
		intf = ipmi.InterfaceLan
	}
	c.WithInterface(intf).
		WithTimeout(g.timeout).
		WithRetry(1).
		WithMaxPrivilegeLevel(mapGoIPMIPrivilege(target.IPMIPrivilege))

	if err := c.Connect(ctx); err != nil {
		return nil, err
	}
	return c, nil
}

func (g *GoIPMIDriver) Collect(ctx context.Context, target model.CollectorTarget, includeAsset bool) (*CollectOutput, error) {
	cctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	c, err := g.openClient(cctx, target)
	if err != nil {
		return nil, fmt.Errorf("go-ipmi 建立会话失败: %w", err)
	}
	defer c.Close(context.Background())

	enabled := toSet(target.EnabledCollectors)
	if len(enabled) == 0 {
		enabled = map[string]bool{"ipmi": true, "dcmi": true, "bmc": true, "chassis": true}
	}

	out := &CollectOutput{
		ProtocolUsed: model.ProtocolIPMIGo,
		PowerState:   model.PowerUnknown,
		Collectors:   map[string]string{},
	}

	var (
		okCount   int
		failCount int
		errs      []string
	)

	// 1) SDR 传感器读数
	if enabled["ipmi"] {
		sensors, err := c.GetSensors(cctx)
		if err != nil {
			out.Collectors["ipmi"] = "failed"
			failCount++
			errs = append(errs, "sensors: "+err.Error())
		} else {
			out.Collectors["ipmi"] = "ok"
			okCount++
			out.Sensors = convertGoIPMISensors(sensors)
		}
	}

	// 2) DCMI 整机功耗
	if enabled["dcmi"] {
		dcmiResp, err := c.GetDCMIPowerReading(cctx)
		if err != nil {
			out.Collectors["dcmi"] = "failed"
			failCount++
			errs = append(errs, "dcmi: "+err.Error())
		} else {
			out.Collectors["dcmi"] = "ok"
			okCount++
			if dcmiResp != nil && dcmiResp.CurrentPower > 0 {
				w := float64(dcmiResp.CurrentPower)
				out.TotalPowerWatts = &w
			}
		}
	}

	// 3) 机箱电源状态
	if enabled["chassis"] {
		chResp, err := c.GetChassisStatus(cctx)
		if err != nil {
			out.Collectors["chassis"] = "failed"
			failCount++
			errs = append(errs, "chassis: "+err.Error())
		} else {
			out.Collectors["chassis"] = "ok"
			okCount++
			if chResp.PowerIsOn {
				out.PowerState = model.PowerOn
			} else {
				out.PowerState = model.PowerOff
			}
		}
	}

	// 4) BMC 设备信息 + FRU 资产
	if enabled["bmc"] && includeAsset {
		asset := &model.ServerAsset{
			ServerID: target.ServerID,
			HardwareDetail: map[string]any{
				"source": "go-ipmi",
			},
		}
		if dev, err := c.GetDeviceID(cctx); err == nil && dev != nil {
			out.Collectors["bmc"] = "ok"
			okCount++
			asset.BMCFirmware = dev.FirmwareVersionStr()
			asset.HardwareDetail["manufacturer_id"] = dev.ManufacturerID
			asset.HardwareDetail["product_id"] = dev.ProductID
		} else if err != nil {
			out.Collectors["bmc"] = "failed"
			failCount++
			errs = append(errs, "bmc: "+err.Error())
		}

		if frus, err := c.GetFRUs(cctx); err == nil {
			for _, f := range frus {
				if f == nil || !f.Present() || f.ProductInfoArea == nil {
					continue
				}
				p := f.ProductInfoArea
				if v := cleanFRUBytes(p.Manufacturer); v != "" && asset.Vendor == "" {
					asset.Vendor = v
				}
				if v := cleanFRUBytes(p.Name); v != "" && asset.Model == "" {
					asset.Model = v
				}
				if v := cleanFRUBytes(p.SerialNumber); v != "" && asset.SerialNumber == "" {
					asset.SerialNumber = v
				}
			}
		}
		if asset.Vendor != "" || asset.Model != "" || asset.BMCFirmware != "" {
			out.Asset = asset
		}
	}

	if okCount == 0 {
		return nil, fmt.Errorf("go-ipmi 所有采集器均失败: %s", strings.Join(errs, "; "))
	}
	if failCount > 0 {
		out.Status = model.StatusPartial
		out.ErrorMessage = "部分 IPMI 采集器失败: " + strings.Join(errs, "; ")
	} else {
		out.Status = model.StatusUp
	}
	return out, nil
}

// CollectSEL 通过纯 Go IPMI 增量读取 SEL 事件日志。
func (g *GoIPMIDriver) CollectSEL(ctx context.Context, target model.CollectorTarget, sinceRecordID string) ([]model.SELEvent, error) {
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	c, err := g.openClient(cctx, target)
	if err != nil {
		return nil, err
	}
	defer c.Close(context.Background())

	var startID uint16
	if sinceRecordID != "" {
		if parsed, err := strconv.ParseUint(sinceRecordID, 10, 16); err == nil {
			startID = uint16(parsed)
		}
	}

	entries, err := c.GetSELEntries(cctx, startID)
	if err != nil {
		return nil, err
	}

	var out []model.SELEvent
	for _, e := range entries {
		if e == nil {
			continue
		}
		recID := strconv.Itoa(int(e.RecordID))
		if sinceRecordID != "" && recID == sinceRecordID {
			continue
		}
		ev := model.SELEvent{
			ServerID:   target.ServerID,
			RecordID:   recID,
			OccurredAt: time.Now().UTC(),
			Severity:   "info",
			RawJSON: map[string]any{
				"source":      "go-ipmi",
				"record_type": e.RecordType.String(),
			},
		}
		if e.Standard != nil {
			if !e.Standard.Timestamp.IsZero() {
				ev.OccurredAt = e.Standard.Timestamp.UTC()
			}
			ev.SensorType = e.Standard.SensorType.String()
			ev.Message = fmt.Sprintf("%s #%d (%s)", e.Standard.SensorType.String(), e.Standard.SensorNumber, e.Standard.EventDir.String())
			ev.Severity = inferSELSeverity(ev.SensorType + " " + ev.Message)
		} else {
			ev.SensorType = "OEM"
			ev.Message = fmt.Sprintf("OEM SEL Record #%d (%s)", e.RecordID, e.RecordType.String())
		}
		out = append(out, ev)
	}
	return out, nil
}

func convertGoIPMISensors(sensors []*types.Sensor) []model.SensorReading {
	out := make([]model.SensorReading, 0, len(sensors))
	for _, s := range sensors {
		if s == nil || s.NotPresent || s.ScanningDisabled {
			continue
		}
		name := strings.TrimSpace(s.Name)
		if name == "" {
			continue
		}
		cat := mapIPMICategory(strings.ToLower(s.SensorType.String()))
		var val *float64
		if s.HasAnalogReading && s.ReadingAvailable {
			v := s.Value
			val = &v
		}
		state := mapGoIPMIThresholdStatus(s.Threshold.ThresholdStatus)
		out = append(out, model.SensorReading{
			Key:      cat + ":" + sanitizeSensorKey(name),
			Name:     name,
			Category: cat,
			Value:    val,
			Unit:     s.SensorUnit.BaseUnit.String(),
			State:    state,
		})
	}
	return out
}

func mapGoIPMIThresholdStatus(st types.SensorThresholdStatus) string {
	switch st {
	case types.SensorThresholdStatus_OK, "":
		return model.SensorStateOK
	case types.SensorThresholdStatus_LNC, types.SensorThresholdStatus_UNC:
		return model.SensorStateWarning
	case types.SensorThresholdStatus_LCR, types.SensorThresholdStatus_LNR,
		types.SensorThresholdStatus_UCR, types.SensorThresholdStatus_UNR:
		return model.SensorStateCritical
	default:
		return model.SensorStateNA
	}
}

func mapGoIPMIPrivilege(priv string) types.PrivilegeLevel {
	switch strings.ToLower(strings.TrimSpace(priv)) {
	case "user":
		return types.PrivilegeLevelUser
	case "operator":
		return types.PrivilegeLevelOperator
	default:
		return types.PrivilegeLevelAdministrator
	}
}

func cleanFRUBytes(b []byte) string {
	return strings.TrimSpace(string(bytes.TrimRight(b, "\x00")))
}

func inferSELSeverity(text string) string {
	lower := strings.ToLower(text)
	switch {
	case strings.Contains(lower, "critical") || strings.Contains(lower, "fail") ||
		strings.Contains(lower, "uncorrectable") || strings.Contains(lower, "overload") ||
		strings.Contains(lower, "non-recoverable"):
		return "critical"
	case strings.Contains(lower, "warn") || strings.Contains(lower, "degrad") ||
		strings.Contains(lower, "ecc") || strings.Contains(lower, "redundancy lost"):
		return "warning"
	default:
		return "info"
	}
}
