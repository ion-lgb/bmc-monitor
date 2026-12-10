package driver

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/ion-lgb/bmc-monitor/internal/model"
)

// RedfishDriver 通过标准 DMTF Redfish HTTPS REST API 采集现代 BMC（iDRAC / iLO / 超微 / 浪潮 / 华为等）。
// 严格遵循只读边界：只发起 HTTP GET 请求，绝不调用任何 Reset / Action / PATCH / POST 写接口。
type RedfishDriver struct {
	client       *http.Client
	scheme       string // 默认 "https"，测试时可设为 "http"
	baseOverride string // 仅供单元测试注入 httptest URL
}

func NewRedfishDriver() *RedfishDriver {
	return &RedfishDriver{
		scheme: "https",
		client: &http.Client{
			Timeout: 8 * time.Second,
			Transport: &http.Transport{
				// 企业内网 BMC 普遍使用自签名证书
				TLSClientConfig:     &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
				MaxIdleConnsPerHost: 4,
				IdleConnTimeout:     30 * time.Second,
			},
		},
	}
}

func (r *RedfishDriver) Name() string {
	return model.ProtocolRedfish
}

func (r *RedfishDriver) baseURL(bmcIP string) string {
	if r.baseOverride != "" {
		return strings.TrimRight(r.baseOverride, "/")
	}
	if strings.Contains(bmcIP, ":") && !strings.HasPrefix(bmcIP, "[") {
		return fmt.Sprintf("%s://[%s]", r.scheme, bmcIP)
	}
	return fmt.Sprintf("%s://%s", r.scheme, bmcIP)
}

func (r *RedfishDriver) getJSON(ctx context.Context, target model.CollectorTarget, path string, dst any) error {
	fullURL := r.baseURL(target.BMCIP) + path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
	if err != nil {
		return err
	}
	req.SetBasicAuth(target.Username, target.Password)
	req.Header.Set("Accept", "application/json")

	resp, err := r.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("Redfish 鉴权失败 (HTTP %d)", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return fmt.Errorf("Redfish %s 返回 HTTP %d: %s", path, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(dst)
}

type rfODataRef struct {
	ODataID string `json:"@odata.id"`
}

type rfCollection struct {
	Members []rfODataRef `json:"Members"`
}

type rfStatus struct {
	State  string `json:"State"`
	Health string `json:"Health"`
}

type rfSystem struct {
	Manufacturer     string `json:"Manufacturer"`
	Model            string `json:"Model"`
	SerialNumber     string `json:"SerialNumber"`
	BiosVersion      string `json:"BiosVersion"`
	PowerState       string `json:"PowerState"`
	ProcessorSummary struct {
		Count int    `json:"Count"`
		Model string `json:"Model"`
	} `json:"ProcessorSummary"`
	MemorySummary struct {
		TotalSystemMemoryGiB float64 `json:"TotalSystemMemoryGiB"`
	} `json:"MemorySummary"`
	PCIeDevices []rfODataRef `json:"PCIeDevices"`
	Storage     *rfODataRef  `json:"Storage"`
	LogServices *rfODataRef  `json:"LogServices"`
}

type rfChassis struct {
	Manufacturer string      `json:"Manufacturer"`
	Model        string      `json:"Model"`
	SerialNumber string      `json:"SerialNumber"`
	PowerState   string      `json:"PowerState"`
	Thermal      *rfODataRef `json:"Thermal"`
	Power        *rfODataRef `json:"Power"`
}

type rfThermal struct {
	Temperatures []struct {
		Name           string   `json:"Name"`
		ReadingCelsius *float64 `json:"ReadingCelsius"`
		Status         rfStatus `json:"Status"`
	} `json:"Temperatures"`
	Fans []struct {
		Name         string   `json:"Name"`
		MemberID     string   `json:"MemberId"`
		Reading      *float64 `json:"Reading"`
		ReadingUnits string   `json:"ReadingUnits"`
		Status       rfStatus `json:"Status"`
	} `json:"Fans"`
}

type rfPower struct {
	PowerControl []struct {
		Name               string   `json:"Name"`
		PowerConsumedWatts *float64 `json:"PowerConsumedWatts"`
	} `json:"PowerControl"`
	Voltages []struct {
		Name         string   `json:"Name"`
		ReadingVolts *float64 `json:"ReadingVolts"`
		Status       rfStatus `json:"Status"`
	} `json:"Voltages"`
	PowerSupplies []struct {
		Name               string   `json:"Name"`
		MemberID           string   `json:"MemberId"`
		PowerInputWatts    *float64 `json:"PowerInputWatts"`
		PowerOutputWatts   *float64 `json:"PowerOutputWatts"`
		LastPowerOutputW   *float64 `json:"LastPowerOutputWatts"`
		EfficiencyPercent  *float64 `json:"EfficiencyPercent"`
		Status             rfStatus `json:"Status"`
	} `json:"PowerSupplies"`
}

type rfManager struct {
	FirmwareVersion string      `json:"FirmwareVersion"`
	Model           string      `json:"Model"`
	LogServices     *rfODataRef `json:"LogServices"`
}

type rfLogService struct {
	ID      string      `json:"Id"`
	Name    string      `json:"Name"`
	Entries *rfODataRef `json:"Entries"`
}

type rfLogEntries struct {
	Members []struct {
		ID         string `json:"Id"`
		Created    string `json:"Created"`
		Severity   string `json:"Severity"`
		SensorType string `json:"SensorType"`
		Message    string `json:"Message"`
		EntryType  string `json:"EntryType"`
	} `json:"Members"`
}

func (r *RedfishDriver) Collect(ctx context.Context, target model.CollectorTarget, includeAsset bool) (*CollectOutput, error) {
	// 1) 探测 Redfish 根入口
	var root struct {
		Systems  *rfODataRef `json:"Systems"`
		Chassis  *rfODataRef `json:"Chassis"`
		Managers *rfODataRef `json:"Managers"`
	}
	if err := r.getJSON(ctx, target, "/redfish/v1", &root); err != nil {
		return nil, err
	}

	out := &CollectOutput{
		ProtocolUsed: model.ProtocolRedfish,
		PowerState:   model.PowerUnknown,
		Collectors:   map[string]string{},
	}

	var (
		okCount   int
		failCount int
		errs      []string
		asset     *model.ServerAsset
	)
	if includeAsset {
		asset = &model.ServerAsset{
			ServerID: target.ServerID,
			HardwareDetail: map[string]any{
				"source": "redfish",
			},
		}
	}

	// 2) System（电源状态 + 硬件资产）
	if root.Systems != nil && root.Systems.ODataID != "" {
		var sysCol rfCollection
		if err := r.getJSON(ctx, target, root.Systems.ODataID, &sysCol); err != nil {
			out.Collectors["system"] = "failed"
			failCount++
			errs = append(errs, "Systems: "+err.Error())
		} else if len(sysCol.Members) > 0 {
			var sys rfSystem
			if err := r.getJSON(ctx, target, sysCol.Members[0].ODataID, &sys); err != nil {
				out.Collectors["system"] = "failed"
				failCount++
				errs = append(errs, "System: "+err.Error())
			} else {
				out.Collectors["system"] = "ok"
				okCount++
				out.PowerState = mapRedfishPowerState(sys.PowerState)
				if asset != nil {
					asset.Vendor = strings.TrimSpace(sys.Manufacturer)
					asset.Model = strings.TrimSpace(sys.Model)
					asset.SerialNumber = strings.TrimSpace(sys.SerialNumber)
					asset.BIOSVersion = strings.TrimSpace(sys.BiosVersion)
					asset.CPUModel = strings.TrimSpace(sys.ProcessorSummary.Model)
					asset.CPUCount = sys.ProcessorSummary.Count
					asset.MemoryTotalGB = int(sys.MemorySummary.TotalSystemMemoryGiB)
					asset.HardwareDetail["pcie_device_count"] = len(sys.PCIeDevices)
				}
			}
		}
	}

	// 3) Chassis -> Thermal & Power
	if root.Chassis != nil && root.Chassis.ODataID != "" {
		var chCol rfCollection
		if err := r.getJSON(ctx, target, root.Chassis.ODataID, &chCol); err != nil {
			out.Collectors["chassis"] = "failed"
			failCount++
			errs = append(errs, "Chassis: "+err.Error())
		} else if len(chCol.Members) > 0 {
			var ch rfChassis
			if err := r.getJSON(ctx, target, chCol.Members[0].ODataID, &ch); err != nil {
				out.Collectors["chassis"] = "failed"
				failCount++
				errs = append(errs, "Chassis[0]: "+err.Error())
			} else {
				out.Collectors["chassis"] = "ok"
				okCount++
				if out.PowerState == model.PowerUnknown {
					out.PowerState = mapRedfishPowerState(ch.PowerState)
				}
				if asset != nil {
					if asset.Vendor == "" {
						asset.Vendor = strings.TrimSpace(ch.Manufacturer)
					}
					if asset.Model == "" {
						asset.Model = strings.TrimSpace(ch.Model)
					}
					if asset.SerialNumber == "" {
						asset.SerialNumber = strings.TrimSpace(ch.SerialNumber)
					}
				}

				// Thermal（温度与风扇）
				if ch.Thermal != nil && ch.Thermal.ODataID != "" {
					var th rfThermal
					if err := r.getJSON(ctx, target, ch.Thermal.ODataID, &th); err != nil {
						out.Collectors["thermal"] = "failed"
						failCount++
						errs = append(errs, "Thermal: "+err.Error())
					} else {
						out.Collectors["thermal"] = "ok"
						okCount++
						for _, t := range th.Temperatures {
							if strings.EqualFold(t.Status.State, "Absent") || strings.EqualFold(t.Status.State, "Disabled") {
								continue
							}
							name := strings.TrimSpace(t.Name)
							if name == "" {
								continue
							}
							out.Sensors = append(out.Sensors, model.SensorReading{
								Key:      "temp:" + sanitizeSensorKey(name),
								Name:     name,
								Category: model.CategoryTemperature,
								Value:    t.ReadingCelsius,
								Unit:     "C",
								State:    mapRedfishHealth(t.Status.Health),
							})
						}
						for _, f := range th.Fans {
							if strings.EqualFold(f.Status.State, "Absent") {
								continue
							}
							name := strings.TrimSpace(f.Name)
							if name == "" {
								name = f.MemberID
							}
							unit := f.ReadingUnits
							if unit == "" {
								unit = "RPM"
							}
							out.Sensors = append(out.Sensors, model.SensorReading{
								Key:      "fan:" + sanitizeSensorKey(name),
								Name:     name,
								Category: model.CategoryFan,
								Value:    f.Reading,
								Unit:     unit,
								State:    mapRedfishHealth(f.Status.Health),
							})
						}
					}
				}

				// Power（整机功耗、电压与 PSU）
				if ch.Power != nil && ch.Power.ODataID != "" {
					var pw rfPower
					if err := r.getJSON(ctx, target, ch.Power.ODataID, &pw); err != nil {
						out.Collectors["power"] = "failed"
						failCount++
						errs = append(errs, "Power: "+err.Error())
					} else {
						out.Collectors["power"] = "ok"
						okCount++
						if len(pw.PowerControl) > 0 && pw.PowerControl[0].PowerConsumedWatts != nil {
							v := *pw.PowerControl[0].PowerConsumedWatts
							out.TotalPowerWatts = &v
						}
						for _, volt := range pw.Voltages {
							if strings.EqualFold(volt.Status.State, "Absent") {
								continue
							}
							name := strings.TrimSpace(volt.Name)
							if name == "" {
								continue
							}
							out.Sensors = append(out.Sensors, model.SensorReading{
								Key:      "voltage:" + sanitizeSensorKey(name),
								Name:     name,
								Category: model.CategoryVoltage,
								Value:    volt.ReadingVolts,
								Unit:     "V",
								State:    mapRedfishHealth(volt.Status.Health),
							})
						}
						var psuSumWatts float64
						var psuHasWatts bool
						for idx, psu := range pw.PowerSupplies {
							if strings.EqualFold(psu.Status.State, "Absent") {
								continue
							}
							name := strings.TrimSpace(psu.Name)
							if name == "" {
								name = fmt.Sprintf("PSU%d", idx+1)
							}
							out.Sensors = append(out.Sensors, model.SensorReading{
								Key:      "discrete:" + sanitizeSensorKey(name),
								Name:     name,
								Category: model.CategoryDiscrete,
								State:    mapRedfishHealth(psu.Status.Health),
							})
							// 计算或直接取 PSU 效率
							if psu.EfficiencyPercent != nil && *psu.EfficiencyPercent > 0 {
								eff := *psu.EfficiencyPercent
								out.Sensors = append(out.Sensors, model.SensorReading{
									Key:      "power:" + sanitizeSensorKey(name+"_Eff"),
									Name:     name + " Efficiency",
									Category: model.CategoryPower,
									Value:    &eff,
									Unit:     "%",
									State:    model.SensorStateOK,
								})
							} else if psu.PowerInputWatts != nil && *psu.PowerInputWatts > 0 {
								outW := psu.PowerOutputWatts
								if outW == nil {
									outW = psu.LastPowerOutputW
								}
								if outW != nil && *outW > 0 && *outW <= *psu.PowerInputWatts {
									eff := (*outW / *psu.PowerInputWatts) * 100.0
									out.Sensors = append(out.Sensors, model.SensorReading{
										Key:      "power:" + sanitizeSensorKey(name+"_Eff"),
										Name:     name + " Efficiency",
										Category: model.CategoryPower,
										Value:    &eff,
										Unit:     "%",
										State:    model.SensorStateOK,
									})
								}
							}
							if psu.PowerInputWatts != nil {
								psuSumWatts += *psu.PowerInputWatts
								psuHasWatts = true
							}
						}
						if out.TotalPowerWatts == nil && psuHasWatts {
							v := psuSumWatts
							out.TotalPowerWatts = &v
						}
					}
				}
			}
		}
	}

	// 4) Managers（获取 BMC 固件版本）
	if includeAsset && root.Managers != nil && root.Managers.ODataID != "" {
		var mCol rfCollection
		if err := r.getJSON(ctx, target, root.Managers.ODataID, &mCol); err == nil && len(mCol.Members) > 0 {
			var mgr rfManager
			if err := r.getJSON(ctx, target, mCol.Members[0].ODataID, &mgr); err == nil {
				out.Collectors["bmc"] = "ok"
				okCount++
				if asset != nil {
					asset.BMCFirmware = strings.TrimSpace(mgr.FirmwareVersion)
				}
			}
		}
	}

	if includeAsset && asset != nil && (asset.Vendor != "" || asset.Model != "" || asset.BMCFirmware != "") {
		out.Asset = asset
	}

	if okCount == 0 {
		return nil, errors.New("Redfish 未采集到任何有效数据: " + strings.Join(errs, "; "))
	}
	if failCount > 0 {
		out.Status = model.StatusPartial
		out.ErrorMessage = "Redfish 部分端点失败: " + strings.Join(errs, "; ")
	} else {
		out.Status = model.StatusUp
	}
	return out, nil
}

// CollectSEL 通过 Redfish Manager/System LogServices 增量拉取硬件事件日志。
func (r *RedfishDriver) CollectSEL(ctx context.Context, target model.CollectorTarget, sinceRecordID string) ([]model.SELEvent, error) {
	var root struct {
		Managers *rfODataRef `json:"Managers"`
		Systems  *rfODataRef `json:"Systems"`
	}
	if err := r.getJSON(ctx, target, "/redfish/v1", &root); err != nil {
		return nil, err
	}

	entriesPath, err := r.findSELLogEntriesPath(ctx, target, root.Managers, root.Systems)
	if err != nil || entriesPath == "" {
		return nil, err
	}

	var entries rfLogEntries
	if err := r.getJSON(ctx, target, entriesPath, &entries); err != nil {
		return nil, err
	}

	var out []model.SELEvent
	for _, m := range entries.Members {
		if m.ID == "" || strings.TrimSpace(m.Message) == "" {
			continue
		}
		if sinceRecordID != "" && m.ID == sinceRecordID {
			continue
		}
		ts, err := time.Parse(time.RFC3339, m.Created)
		if err != nil {
			ts = time.Now().UTC()
		}
		out = append(out, model.SELEvent{
			ServerID:   target.ServerID,
			RecordID:   m.ID,
			OccurredAt: ts,
			Severity:   mapRedfishSeverity(m.Severity),
			SensorType: strings.TrimSpace(m.SensorType),
			Message:    strings.TrimSpace(m.Message),
			RawJSON: map[string]any{
				"source":     "redfish",
				"entry_type": m.EntryType,
			},
		})
	}
	return out, nil
}

func (r *RedfishDriver) findSELLogEntriesPath(ctx context.Context, target model.CollectorTarget, managers, systems *rfODataRef) (string, error) {
	candidates := []*rfODataRef{managers, systems}
	for _, colRef := range candidates {
		if colRef == nil || colRef.ODataID == "" {
			continue
		}
		var col rfCollection
		if err := r.getJSON(ctx, target, colRef.ODataID, &col); err != nil || len(col.Members) == 0 {
			continue
		}
		var holder struct {
			LogServices *rfODataRef `json:"LogServices"`
		}
		if err := r.getJSON(ctx, target, col.Members[0].ODataID, &holder); err != nil || holder.LogServices == nil {
			continue
		}
		var logs rfCollection
		if err := r.getJSON(ctx, target, holder.LogServices.ODataID, &logs); err != nil {
			continue
		}
		var fallback string
		for _, lr := range logs.Members {
			var ls rfLogService
			if err := r.getJSON(ctx, target, lr.ODataID, &ls); err != nil || ls.Entries == nil {
				continue
			}
			lower := strings.ToLower(ls.ID + " " + ls.Name)
			if strings.Contains(lower, "sel") || strings.Contains(lower, "event") || strings.Contains(lower, "iml") {
				return ls.Entries.ODataID, nil
			}
			if fallback == "" {
				fallback = ls.Entries.ODataID
			}
		}
		if fallback != "" {
			return fallback, nil
		}
	}
	return "", nil
}

func mapRedfishPowerState(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "on", "poweringon":
		return model.PowerOn
	case "off", "poweringoff":
		return model.PowerOff
	default:
		return model.PowerUnknown
	}
}

func mapRedfishHealth(h string) string {
	switch strings.ToLower(strings.TrimSpace(h)) {
	case "ok", "":
		return model.SensorStateOK
	case "warning":
		return model.SensorStateWarning
	case "critical":
		return model.SensorStateCritical
	default:
		return model.SensorStateNA
	}
}

func mapRedfishSeverity(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "critical":
		return "critical"
	case "warning":
		return "warning"
	default:
		return "info"
	}
}

func sanitizeSensorKey(name string) string {
	repl := strings.NewReplacer(" ", "_", "/", "_", ":", "_", ",", "_")
	return repl.Replace(strings.TrimSpace(name))
}
