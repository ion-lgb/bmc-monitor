package normalizer

import (
	"testing"

	"github.com/ion-lgb/bmc-monitor/internal/model"
)

func f64(v float64) *float64 { return &v }

func TestNormalizeExcludesThresholdRefsAndInternalInlet(t *testing.T) {
	sensors := []model.SensorReading{
		{Key: "temp:CPU1_Temp", Name: "CPU1 Temp", Category: model.CategoryTemperature, Value: f64(68), State: model.SensorStateOK},
		{Key: "temp:CPU2_Temp", Name: "CPU2 Temp", Category: model.CategoryTemperature, Value: f64(72), State: model.SensorStateOK},
		{Key: "temp:CPU_TJMAX", Name: "CPU1 TJMAX", Category: model.CategoryTemperature, Value: f64(97), State: model.SensorStateOK},
		{Key: "temp:Vcpu1VRM", Name: "Vcpu1VRM Temp", Category: model.CategoryTemperature, Value: f64(81), State: model.SensorStateOK},
		{Key: "temp:Inlet", Name: "Inlet Temp", Category: model.CategoryTemperature, Value: f64(22.5), State: model.SensorStateOK},
		{Key: "temp:MB_Inlet", Name: "MB_Inlet Temp", Category: model.CategoryTemperature, Value: f64(36.0), State: model.SensorStateOK},
		{Key: "temp:Outlet", Name: "Exhaust Temp", Category: model.CategoryTemperature, Value: f64(38.0), State: model.SensorStateOK},
		{Key: "temp:GPU0", Name: "GPU0 Temp", Category: model.CategoryTemperature, Value: f64(63.0), State: model.SensorStateOK},
		{Key: "fan:FAN1", Name: "FAN1", Category: model.CategoryFan, Value: f64(0), State: model.SensorStateCritical},
	}

	power := 450.0
	norm, sum := Normalize(sensors, &power, 0, 0)

	if !norm[2].IsThresholdRef {
		t.Fatalf("expected CPU1 TJMAX to be marked IsThresholdRef")
	}
	if sum.MaxCPUTempC == nil || *sum.MaxCPUTempC != 72 {
		t.Fatalf("expected MaxCPUTempC=72 (excluding TJMAX and VRM), got %v", sum.MaxCPUTempC)
	}
	if sum.InletTempC == nil || *sum.InletTempC != 22.5 {
		t.Fatalf("expected InletTempC=22.5 (excluding MB_Inlet), got %v", sum.InletTempC)
	}
	if sum.OutletTempC == nil || *sum.OutletTempC != 38.0 {
		t.Fatalf("expected OutletTempC=38.0, got %v", sum.OutletTempC)
	}
	if sum.CPUCount != 2 {
		t.Fatalf("expected fallback CPUCount=2, got %d", sum.CPUCount)
	}
	if sum.GPUCount != 1 {
		t.Fatalf("expected GPUCount=1, got %d", sum.GPUCount)
	}
	if sum.AbnormalSensorCount != 1 {
		t.Fatalf("expected AbnormalSensorCount=1, got %d", sum.AbnormalSensorCount)
	}
}
