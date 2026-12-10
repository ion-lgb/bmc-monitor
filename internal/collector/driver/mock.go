package driver

import (
	"context"
	"fmt"
	"hash/fnv"
	"math"
	"strings"
	"time"

	"github.com/ion-lgb/bmc-monitor/internal/model"
)

// MockDriver 模拟多厂商真实 BMC（Dell / Supermicro / HPE / Inspur），
// 用于本地联调、前端开发和千台级稳定性压测，无需物理服务器即可跑通完整数据闭环。
type MockDriver struct{}

func NewMockDriver() *MockDriver {
	return &MockDriver{}
}

func (m *MockDriver) Name() string {
	return model.ProtocolMock
}

type mockProfile struct {
	vendor       string
	modelName    string
	bmcFirmware  string
	biosVersion  string
	cpuModel     string
	cpuCount     int
	memGB        int
	gpuCount     int
	basePowerW   float64
	baseInletC   float64
	baseCPUDelta float64
}

var mockProfiles = []mockProfile{
	{
		vendor: "Dell Inc.", modelName: "PowerEdge R750xa", bmcFirmware: "iDRAC9 7.10.30",
		biosVersion: "2.1.2", cpuModel: "Intel Xeon Gold 6338", cpuCount: 2, memGB: 512, gpuCount: 4,
		basePowerW: 920, baseInletC: 22.0, baseCPUDelta: 42.0,
	},
	{
		vendor: "Supermicro", modelName: "SYS-420GP-TNAR", bmcFirmware: "BMC 01.02.18",
		biosVersion: "3.4", cpuModel: "Intel Xeon Platinum 8358", cpuCount: 2, memGB: 1024, gpuCount: 8,
		basePowerW: 2150, baseInletC: 23.5, baseCPUDelta: 46.0,
	},
	{
		vendor: "HPE", modelName: "ProLiant DL380 Gen10", bmcFirmware: "iLO 5 v2.95",
		biosVersion: "U30 v2.76", cpuModel: "Intel Xeon Silver 4214R", cpuCount: 2, memGB: 256, gpuCount: 0,
		basePowerW: 245, baseInletC: 21.0, baseCPUDelta: 33.0,
	},
	{
		vendor: "Inspur", modelName: "NF5468M6", bmcFirmware: "BMC 4.21.05",
		biosVersion: "06.01.02", cpuModel: "AMD EPYC 7763", cpuCount: 2, memGB: 512, gpuCount: 4,
		basePowerW: 1180, baseInletC: 22.8, baseCPUDelta: 44.0,
	},
}

func (m *MockDriver) Collect(_ context.Context, target model.CollectorTarget, includeAsset bool) (*CollectOutput, error) {
	// 约定两个特殊尾号便于演示和端到端测试各种异常状态：
	// - *.250: 模拟 BMC 失联（down）
	// - *.251: 模拟不支持 DCMI 功耗读数（partial / 无功耗）
	if strings.HasSuffix(target.BMCIP, ".250") {
		return &CollectOutput{
			ProtocolUsed: model.ProtocolMock,
			Status:       model.StatusDown,
			PowerState:   model.PowerUnknown,
			Collectors: map[string]string{
				"ipmi": "failed", "dcmi": "failed", "bmc": "failed", "chassis": "failed",
			},
			ErrorMessage: "模拟故障：BMC 管理口超时无响应（检查 UDP 623 / 账号密码）",
		}, nil
	}

	h := hashIP(target.BMCIP)
	prof := mockProfiles[h%uint32(len(mockProfiles))]

	// 随时间产生平滑周期波动，让前端曲线图看起来真实自然
	nowSec := float64(time.Now().Unix())
	phase := float64(h%360) * math.Pi / 180.0
	wave := math.Sin(nowSec/90.0+phase)*0.6 + math.Cos(nowSec/27.0+phase)*0.4

	noDCMI := strings.HasSuffix(target.BMCIP, ".251")
	inlet := round1(prof.baseInletC + wave*1.1)
	outlet := round1(inlet + 12.5 + wave*1.8)
	psuEff := round1(92.4 + wave*0.9)

	sensors := []model.SensorReading{
		{Key: "temp:Inlet_Temp", Name: "Inlet Temp", Category: model.CategoryTemperature, Value: fptr(inlet), Unit: "C", State: model.SensorStateOK},
		{Key: "temp:MB_Inlet_Temp", Name: "MB_Inlet Temp", Category: model.CategoryTemperature, Value: fptr(round1(inlet + 9.5)), Unit: "C", State: model.SensorStateOK},
		{Key: "temp:Outlet_Temp", Name: "Exhaust Temp", Category: model.CategoryTemperature, Value: fptr(outlet), Unit: "C", State: model.SensorStateOK},
		{Key: "temp:CPU_TJMAX", Name: "CPU1 TJMAX", Category: model.CategoryTemperature, Value: fptr(97.0), Unit: "C", State: model.SensorStateOK},
		{Key: "voltage:PSU1_Vin", Name: "PSU1 Input Voltage", Category: model.CategoryVoltage, Value: fptr(round1(228.5 + wave*1.2)), Unit: "V", State: model.SensorStateOK},
		{Key: "voltage:12V", Name: "System 12V", Category: model.CategoryVoltage, Value: fptr(round2(12.04 + wave*0.04)), Unit: "V", State: model.SensorStateOK},
		{Key: "voltage:VBAT", Name: "CMOS Battery", Category: model.CategoryVoltage, Value: fptr(3.12), Unit: "V", State: model.SensorStateOK},
		{Key: "power:PSU_Eff", Name: "PSU Efficiency", Category: model.CategoryPower, Value: fptr(psuEff), Unit: "%", State: model.SensorStateOK},
	}

	for i := 1; i <= prof.cpuCount; i++ {
		cpuT := round1(inlet + prof.baseCPUDelta + float64(i)*1.5 + wave*4.5)
		state := model.SensorStateOK
		if cpuT > 88 {
			state = model.SensorStateWarning
		}
		sensors = append(sensors, model.SensorReading{
			Key:      fmt.Sprintf("temp:CPU%d_Temp", i),
			Name:     fmt.Sprintf("CPU%d Temp", i),
			Category: model.CategoryTemperature,
			Value:    fptr(cpuT),
			Unit:     "C",
			State:    state,
		})
	}

	for i := 0; i < prof.gpuCount; i++ {
		gpuT := round1(inlet + 38.0 + float64(i)*1.2 + wave*5.5)
		sensors = append(sensors, model.SensorReading{
			Key:      fmt.Sprintf("temp:GPU%d_Temp", i),
			Name:     fmt.Sprintf("GPU%d Temp", i),
			Category: model.CategoryTemperature,
			Value:    fptr(gpuT),
			Unit:     "C",
			State:    model.SensorStateOK,
		})
	}

	for i := 1; i <= 4; i++ {
		rpm := round1(4800 + float64(i)*120 + wave*350)
		sensors = append(sensors, model.SensorReading{
			Key:      fmt.Sprintf("fan:FAN%d", i),
			Name:     fmt.Sprintf("FAN%d", i),
			Category: model.CategoryFan,
			Value:    fptr(rpm),
			Unit:     "RPM",
			State:    model.SensorStateOK,
		})
	}

	var totalPower *float64
	status := model.StatusUp
	collectors := map[string]string{
		"ipmi": "ok", "dcmi": "ok", "bmc": "ok", "chassis": "ok",
	}
	errMsg := ""
	if noDCMI {
		status = model.StatusPartial
		collectors["dcmi"] = "failed"
		errMsg = "该 BMC 不支持 DCMI 功耗读数（其余传感器正常）"
	} else {
		p := round1(prof.basePowerW * (1.0 + wave*0.08))
		totalPower = &p
	}

	var asset *model.ServerAsset
	if includeAsset {
		asset = &model.ServerAsset{
			ServerID:      target.ServerID,
			Vendor:        prof.vendor,
			Model:         prof.modelName,
			SerialNumber:  fmt.Sprintf("SN-%08X", h),
			BMCFirmware:   prof.bmcFirmware,
			BIOSVersion:   prof.biosVersion,
			CPUModel:      prof.cpuModel,
			CPUCount:      prof.cpuCount,
			MemoryTotalGB: prof.memGB,
			GPUCount:      prof.gpuCount,
			HardwareDetail: map[string]any{
				"source":         "mock-redfish-fru",
				"psu_redundancy": "2x 1600W Platinum (Active/Active)",
				"dimm_slots":     fmt.Sprintf("%d/%d Populated (%d GB DDR4/DDR5 ECC)", prof.memGB/32, 32, prof.memGB),
				"storage_drives": "2x 960GB NVMe RAID1 + 4x 7.68TB NVMe",
				"nics":           "2x 25GbE SFP28 + 1x 1GbE OOB",
			},
		}
	}

	return &CollectOutput{
		ProtocolUsed:    model.ProtocolMock,
		Status:          status,
		PowerState:      model.PowerOn,
		Collectors:      collectors,
		TotalPowerWatts: totalPower,
		Sensors:         sensors,
		Asset:           asset,
		ErrorMessage:    errMsg,
	}, nil
}

// CollectSEL 生成逼真的硬件 SEL 事件日志，便于本地演示与端到端测试 SEL 检索链路。
func (m *MockDriver) CollectSEL(_ context.Context, target model.CollectorTarget, sinceRecordID string) ([]model.SELEvent, error) {
	if strings.HasSuffix(target.BMCIP, ".250") {
		return nil, fmt.Errorf("模拟故障：BMC 失联无法读取 SEL")
	}
	// 仿真主机仅产生一次初始历史事件集合，避免无意义刷屏
	if sinceRecordID != "" {
		return nil, nil
	}

	now := time.Now().UTC()
	h := hashIP(target.BMCIP)
	events := []model.SELEvent{
		{
			ServerID:   target.ServerID,
			RecordID:   "1001",
			OccurredAt: now.Add(-6 * time.Hour),
			Severity:   "info",
			SensorType: "System Boot Initiated",
			Message:    "System Chassis: Power Up / BIOS POST Completed",
			RawJSON:    map[string]any{"source": "mock"},
		},
		{
			ServerID:   target.ServerID,
			RecordID:   "1002",
			OccurredAt: now.Add(-2 * time.Hour),
			Severity:   "info",
			SensorType: "Power Supply",
			Message:    "PSU1/PSU2 Redundancy: Fully Redundant",
			RawJSON:    map[string]any{"source": "mock"},
		},
	}
	if h%2 == 0 {
		events = append(events, model.SELEvent{
			ServerID:   target.ServerID,
			RecordID:   "1003",
			OccurredAt: now.Add(-45 * time.Minute),
			Severity:   "warning",
			SensorType: "Memory",
			Message:    "DIMM_A2: Correctable ECC Memory Error logged (Single-bit)",
			RawJSON:    map[string]any{"source": "mock"},
		})
	}
	if strings.HasSuffix(target.BMCIP, ".251") {
		events = append(events, model.SELEvent{
			ServerID:   target.ServerID,
			RecordID:   "1004",
			OccurredAt: now.Add(-15 * time.Minute),
			Severity:   "critical",
			SensorType: "Power Unit",
			Message:    "DCMI Power Reading Sensor: Command not supported by BMC firmware",
			RawJSON:    map[string]any{"source": "mock"},
		})
	}
	return events, nil
}

func hashIP(ip string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(ip))
	return h.Sum32()
}

func fptr(v float64) *float64 { return &v }
func round1(v float64) float64 { return math.Round(v*10) / 10 }
func round2(v float64) float64 { return math.Round(v*100) / 100 }

