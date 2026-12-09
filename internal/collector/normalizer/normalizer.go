package normalizer

import (
	"math"
	"regexp"
	"strings"

	"github.com/ion-lgb/bmc-monitor/internal/model"
)

var (
	// 延续 v1 实战经验：CPU_TJMAX / TControl / Limit / Max / Min 等属于参考阈值常量，不是实测温度。
	reTempThresholdRef = regexp.MustCompile(`(?i)(tjmax|tcontrol|tlimit|limit|max|min|margin|setpoint)`)
	reCPUTemp          = regexp.MustCompile(`(?i)^cpu\s*[_-]?\s*(\d+)?\s*(temp|core|pkg|package|die)?`)
	reCPUVRMExclude    = regexp.MustCompile(`(?i)(vrm|dimm|vr_|vcpu)`)
	reGPUTemp          = regexp.MustCompile(`(?i)(gpu|nvme_gpu|hgx).*temp|temp.*gpu|^gpu\s*[_-]?\s*\d+`)
	reInletTemp        = regexp.MustCompile(`(?i)(inlet|ambient|front.*temp|sys.*inlet)`)
	reInternalInlet    = regexp.MustCompile(`(?i)(mb_inlet|sw_inlet|board_inlet|pch_inlet)`)
	reOutletTemp       = regexp.MustCompile(`(?i)(outlet|exhaust|rear.*temp)`)
	rePSUEfficiency    = regexp.MustCompile(`(?i)psu.*eff`)
)

// Normalize 对原始传感器列表进行分类标注、过滤参考常量并计算主机级摘要指标。
func Normalize(sensors []model.SensorReading, totalPowerWatts *float64, cpuCountHint, gpuCountHint int) ([]model.SensorReading, model.HostSummary) {
	out := make([]model.SensorReading, len(sensors))
	var (
		summary      model.HostSummary
		inletMin     *float64
		outletMax    *float64
		maxCPUTemp   *float64
		maxGPUTemp   *float64
		psuEffSum    float64
		psuEffCnt    int
		cpuTempNames = map[string]struct{}{}
		gpuTempNames = map[string]struct{}{}
	)

	summary.TotalPowerWatts = totalPowerWatts

	for i, sr := range sensors {
		s := sr
		name := strings.TrimSpace(s.Name)

		if s.Category == model.CategoryTemperature {
			if reTempThresholdRef.MatchString(name) {
				s.IsThresholdRef = true
			}
			if s.Value != nil && !math.IsNaN(*s.Value) && !s.IsThresholdRef {
				v := *s.Value
				// CPU 温度（排除 VRM / DIMM 探头）
				if reCPUTemp.MatchString(name) && !reCPUVRMExclude.MatchString(name) {
					s.Subsystem = "cpu"
					cpuTempNames[strings.ToLower(name)] = struct{}{}
					maxCPUTemp = ptrMax(maxCPUTemp, v)
				}
				// GPU 温度
				if reGPUTemp.MatchString(name) {
					s.Subsystem = "gpu"
					gpuTempNames[strings.ToLower(name)] = struct{}{}
					maxGPUTemp = ptrMax(maxGPUTemp, v)
				}
				// 进风温度：取前部 inlet 传感器最小值，排除主板内部 MB_Inlet / SW_Inlet
				if reInletTemp.MatchString(name) && !reInternalInlet.MatchString(name) {
					s.Subsystem = "inlet"
					inletMin = ptrMin(inletMin, v)
				}
				// 出风温度
				if reOutletTemp.MatchString(name) {
					s.Subsystem = "outlet"
					outletMax = ptrMax(outletMax, v)
				}
			}
		}

		if s.Category == model.CategoryPower && s.Value != nil && rePSUEfficiency.MatchString(name) {
			if *s.Value > 0 && *s.Value <= 100 {
				psuEffSum += *s.Value
				psuEffCnt++
			}
		}

		if !s.IsThresholdRef && (s.State == model.SensorStateWarning || s.State == model.SensorStateCritical) {
			summary.AbnormalSensorCount++
		}

		out[i] = s
	}

	summary.InletTempC = inletMin
	summary.OutletTempC = outletMax
	summary.MaxCPUTempC = maxCPUTemp
	summary.MaxGPUTempC = maxGPUTemp

	if psuEffCnt > 0 {
		avg := math.Round((psuEffSum/float64(psuEffCnt))*10) / 10
		summary.PSUEfficiencyPct = &avg
	}

	// CPU 计数：优先使用资产/Processor 传感器计数，拿不到时回退到有效 CPU 温度探头数（兼容超微主板）
	if cpuCountHint > 0 {
		summary.CPUCount = cpuCountHint
	} else {
		summary.CPUCount = len(cpuTempNames)
	}
	if gpuCountHint > 0 {
		summary.GPUCount = gpuCountHint
	} else {
		summary.GPUCount = len(gpuTempNames)
	}

	return out, summary
}

func ptrMin(cur *float64, v float64) *float64 {
	if cur == nil || v < *cur {
		nv := v
		return &nv
	}
	return cur
}

func ptrMax(cur *float64, v float64) *float64 {
	if cur == nil || v > *cur {
		nv := v
		return &nv
	}
	return cur
}
