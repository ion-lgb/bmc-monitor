package driver

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ion-lgb/bmc-monitor/internal/model"
)

// FreeIPMIDriver 通过调用宿主机/容器内置的 freeipmi CLI 工具采集 BMC，
// 完整保留 v1 验证过的 authcap、LAN_2_0 / LAN、privilege 兼容选项。
type FreeIPMIDriver struct {
	cmdTimeout time.Duration
}

func NewFreeIPMIDriver() *FreeIPMIDriver {
	return &FreeIPMIDriver{cmdTimeout: 8 * time.Second}
}

func (f *FreeIPMIDriver) Name() string {
	return model.ProtocolIPMIFreeIPMI
}

func (f *FreeIPMIDriver) Collect(ctx context.Context, target model.CollectorTarget, includeAsset bool) (*CollectOutput, error) {
	if _, err := exec.LookPath("ipmi-sensors"); err != nil {
		return &CollectOutput{
			ProtocolUsed: model.ProtocolIPMIFreeIPMI,
			Status:       model.StatusDown,
			PowerState:   model.PowerUnknown,
			ErrorMessage: "采集器环境未安装 freeipmi-tools（缺少 ipmi-sensors 命令）",
		}, nil
	}

	enabled := toSet(target.EnabledCollectors)
	if len(enabled) == 0 {
		enabled = map[string]bool{"ipmi": true, "dcmi": true, "bmc": true, "chassis": true}
	}

	out := &CollectOutput{
		ProtocolUsed: model.ProtocolIPMIFreeIPMI,
		PowerState:   model.PowerUnknown,
		Collectors:   map[string]string{},
	}

	okCount := 0
	failCount := 0
	var errs []string

	// 1) 传感器读数 (ipmi-sensors)
	if enabled["ipmi"] {
		args := append(f.baseArgs(target), "--comma-separated-output", "--no-header-output", "--output-sensor-state", "--ignore-not-available-sensors")
		raw, err := f.runCmd(ctx, "ipmi-sensors", args...)
		if err != nil {
			out.Collectors["ipmi"] = "failed"
			failCount++
			errs = append(errs, "ipmi-sensors: "+err.Error())
		} else {
			out.Collectors["ipmi"] = "ok"
			okCount++
			out.Sensors = parseFreeIPMISensors(raw)
		}
	}

	// 2) 整机功耗 (ipmi-dcmi)
	if enabled["dcmi"] {
		args := append(f.baseArgs(target), "--get-system-power-statistics")
		raw, err := f.runCmd(ctx, "ipmi-dcmi", args...)
		if err != nil {
			out.Collectors["dcmi"] = "failed"
			failCount++
			errs = append(errs, "ipmi-dcmi: "+err.Error())
		} else {
			out.Collectors["dcmi"] = "ok"
			okCount++
			out.TotalPowerWatts = parseDCMIPower(raw)
		}
	}

	// 3) 电源状态 (ipmi-chassis)
	if enabled["chassis"] {
		args := append(f.baseArgs(target), "--get-chassis-status")
		raw, err := f.runCmd(ctx, "ipmi-chassis", args...)
		if err != nil {
			out.Collectors["chassis"] = "failed"
			failCount++
			errs = append(errs, "ipmi-chassis: "+err.Error())
		} else {
			out.Collectors["chassis"] = "ok"
			okCount++
			out.PowerState = parseChassisPowerState(raw)
		}
	}

	// 4) BMC 固件与厂商信息 (bmc-info + ipmi-fru)
	if enabled["bmc"] && includeAsset {
		args := f.baseArgs(target)
		raw, err := f.runCmd(ctx, "bmc-info", args...)
		if err != nil {
			out.Collectors["bmc"] = "failed"
			failCount++
			errs = append(errs, "bmc-info: "+err.Error())
		} else {
			out.Collectors["bmc"] = "ok"
			okCount++
			asset := parseBMCInfo(target, raw)
			// 尝试附带 FRU（失败不影响整体状态）
			if fruRaw, ferr := f.runCmd(ctx, "ipmi-fru", f.baseArgs(target)...); ferr == nil {
				enrichAssetFromFRU(asset, fruRaw)
			}
			out.Asset = asset
		}
	}

	switch {
	case okCount == 0:
		out.Status = model.StatusDown
		out.ErrorMessage = "所有采集器均失败。建议依次排查：1) 账号密码 2) 权限级别(administrator) 3) driver(LAN_2_0/LAN) 4) authcap 兼容开关与 UDP 623 网络。"
		if len(errs) > 0 {
			out.ErrorMessage += " 原始错误: " + strings.Join(errs, "; ")
		}
	case failCount > 0:
		out.Status = model.StatusPartial
		out.ErrorMessage = "部分采集器失败: " + strings.Join(errs, "; ")
	default:
		out.Status = model.StatusUp
	}
	return out, nil
}

func (f *FreeIPMIDriver) baseArgs(target model.CollectorTarget) []string {
	driverName := target.IPMIDriver
	if driverName == "" {
		driverName = "LAN_2_0"
	}
	priv := target.IPMIPrivilege
	if priv == "" {
		priv = "administrator"
	}
	args := []string{
		"-h", target.BMCIP,
		"-u", target.Username,
		"-p", target.Password,
		"-D", driverName,
		"-l", strings.ToUpper(priv),
	}
	if target.Authcap {
		args = append(args, "-W", "authcap")
	}
	return args
}

func (f *FreeIPMIDriver) runCmd(ctx context.Context, name string, args ...string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, f.cmdTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", errors.New(msg)
	}
	return stdout.String(), nil
}

func parseFreeIPMISensors(raw string) []model.SensorReading {
	r := csv.NewReader(strings.NewReader(raw))
	r.FieldsPerRecord = -1
	records, err := r.ReadAll()
	if err != nil {
		return nil
	}

	out := make([]model.SensorReading, 0, len(records))
	for _, rec := range records {
		// 格式: ID,Name,Type,State,Reading,Units,Event
		if len(rec) < 6 {
			continue
		}
		name := strings.TrimSpace(rec[1])
		sType := strings.ToLower(strings.TrimSpace(rec[2]))
		stateRaw := strings.ToLower(strings.TrimSpace(rec[3]))
		valRaw := strings.TrimSpace(rec[4])
		unit := strings.TrimSpace(rec[5])

		cat := mapIPMICategory(sType)
		state := mapIPMIState(stateRaw)
		var val *float64
		if v, err := strconv.ParseFloat(valRaw, 64); err == nil {
			val = &v
		}
		key := cat + ":" + strings.ReplaceAll(name, " ", "_")
		out = append(out, model.SensorReading{
			Key:      key,
			Name:     name,
			Category: cat,
			Value:    val,
			Unit:     unit,
			State:    state,
		})
	}
	return out
}

func mapIPMICategory(t string) string {
	switch {
	case strings.Contains(t, "temp"):
		return model.CategoryTemperature
	case strings.Contains(t, "fan"):
		return model.CategoryFan
	case strings.Contains(t, "volt"):
		return model.CategoryVoltage
	case strings.Contains(t, "power") || strings.Contains(t, "current"):
		return model.CategoryPower
	default:
		return model.CategoryDiscrete
	}
}

func mapIPMIState(s string) string {
	switch {
	case s == "nominal" || s == "ok":
		return model.SensorStateOK
	case strings.Contains(s, "warn"):
		return model.SensorStateWarning
	case strings.Contains(s, "crit"):
		return model.SensorStateCritical
	default:
		return model.SensorStateNA
	}
}

var reDCMIPower = regexp.MustCompile(`(?i)Current Power\s*:\s*([0-9]+(?:\.[0-9]+)?)\s*Watts`)

func parseDCMIPower(raw string) *float64 {
	m := reDCMIPower.FindStringSubmatch(raw)
	if len(m) < 2 {
		return nil
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return nil
	}
	return &v
}

func parseChassisPowerState(raw string) string {
	lower := strings.ToLower(raw)
	for _, line := range strings.Split(lower, "\n") {
		if strings.Contains(line, "system power") {
			if strings.Contains(line, ": on") {
				return model.PowerOn
			}
			if strings.Contains(line, ": off") {
				return model.PowerOff
			}
		}
	}
	return model.PowerUnknown
}

func parseBMCInfo(target model.CollectorTarget, raw string) *model.ServerAsset {
	asset := &model.ServerAsset{
		ServerID: target.ServerID,
		HardwareDetail: map[string]any{
			"source": "freeipmi",
		},
	}
	for _, line := range strings.Split(raw, "\n") {
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(parts[0]))
		v := strings.TrimSpace(parts[1])
		switch {
		case strings.Contains(k, "manufacturer id"):
			asset.Vendor = v
		case strings.Contains(k, "firmware revision"):
			asset.BMCFirmware = v
		}
	}
	return asset
}

func enrichAssetFromFRU(asset *model.ServerAsset, raw string) {
	for _, line := range strings.Split(raw, "\n") {
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(parts[0]))
		v := strings.TrimSpace(parts[1])
		if v == "" || strings.EqualFold(v, "n/a") {
			continue
		}
		switch {
		case strings.Contains(k, "product manufacturer") && asset.Vendor == "":
			asset.Vendor = v
		case strings.Contains(k, "product name") && asset.Model == "":
			asset.Model = v
		case strings.Contains(k, "product serial number") && asset.SerialNumber == "":
			asset.SerialNumber = v
		}
	}
}

func toSet(items []string) map[string]bool {
	out := make(map[string]bool, len(items))
	for _, item := range items {
		out[strings.TrimSpace(item)] = true
	}
	return out
}

// CollectSEL 通过 freeipmi 的 ipmi-sel 命令增量拉取硬件事件日志。
func (f *FreeIPMIDriver) CollectSEL(ctx context.Context, target model.CollectorTarget, sinceRecordID string) ([]model.SELEvent, error) {
	if _, err := exec.LookPath("ipmi-sel"); err != nil {
		return nil, errors.New("采集器环境未安装 freeipmi-tools（缺少 ipmi-sel 命令）")
	}
	args := append(f.baseArgs(target), "--comma-separated-output", "--no-header-output", "--output-event-state")
	raw, err := f.runCmd(ctx, "ipmi-sel", args...)
	if err != nil {
		return nil, err
	}
	return parseFreeIPMISEL(target, raw, sinceRecordID), nil
}

func parseFreeIPMISEL(target model.CollectorTarget, raw, sinceRecordID string) []model.SELEvent {
	r := csv.NewReader(strings.NewReader(raw))
	r.FieldsPerRecord = -1
	records, err := r.ReadAll()
	if err != nil {
		return nil
	}
	sinceNum, hasSince := strconv.Atoi(sinceRecordID)

	var out []model.SELEvent
	for _, rec := range records {
		// 格式: ID,Date,Time,Name,Type,State,Event
		if len(rec) < 7 {
			continue
		}
		recID := strings.TrimSpace(rec[0])
		if hasSince == nil {
			if n, err := strconv.Atoi(recID); err == nil && n <= sinceNum {
				continue
			}
		} else if sinceRecordID != "" && recID == sinceRecordID {
			continue
		}

		dtStr := strings.TrimSpace(rec[1]) + " " + strings.TrimSpace(rec[2])
		ts, err := time.Parse("Jan-02-2006 15:04:05", dtStr)
		if err != nil {
			ts = time.Now().UTC()
		}
		sensorName := strings.TrimSpace(rec[3])
		sensorType := strings.TrimSpace(rec[4])
		stateRaw := strings.TrimSpace(rec[5])
		eventText := strings.TrimSpace(rec[6])

		sev := "info"
		switch strings.ToLower(stateRaw) {
		case "critical":
			sev = "critical"
		case "warning":
			sev = "warning"
		default:
			sev = inferSELSeverity(eventText)
		}

		msg := eventText
		if sensorName != "" {
			msg = sensorName + ": " + eventText
		}
		out = append(out, model.SELEvent{
			ServerID:   target.ServerID,
			RecordID:   recID,
			OccurredAt: ts.UTC(),
			Severity:   sev,
			SensorType: sensorType,
			Message:    msg,
			RawJSON: map[string]any{
				"source": "freeipmi",
				"state":  stateRaw,
			},
		})
	}
	return out
}

