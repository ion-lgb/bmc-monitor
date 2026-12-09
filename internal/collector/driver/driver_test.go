package driver

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/ion-lgb/bmc-monitor/internal/model"
)

func TestMockDriverStates(t *testing.T) {
	drv := NewMockDriver()
	ctx := context.Background()

	// 正常主机
	okOut, err := drv.Collect(ctx, model.CollectorTarget{
		ServerID: uuid.New(),
		BMCIP:    "10.20.0.11",
	}, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if okOut.Status != model.StatusUp || okOut.PowerState != model.PowerOn || okOut.TotalPowerWatts == nil {
		t.Fatalf("expected healthy mock server with power, got %+v", okOut)
	}
	if okOut.Asset == nil || okOut.Asset.Model == "" {
		t.Fatalf("expected asset snapshot when includeAsset=true")
	}

	// .250 模拟失联
	downOut, _ := drv.Collect(ctx, model.CollectorTarget{
		ServerID: uuid.New(),
		BMCIP:    "10.20.0.250",
	}, false)
	if downOut.Status != model.StatusDown {
		t.Fatalf("expected down status for .250, got %s", downOut.Status)
	}

	// .251 模拟不支持 DCMI 功耗（partial）
	partialOut, _ := drv.Collect(ctx, model.CollectorTarget{
		ServerID: uuid.New(),
		BMCIP:    "10.20.0.251",
	}, false)
	if partialOut.Status != model.StatusPartial || partialOut.TotalPowerWatts != nil {
		t.Fatalf("expected partial status with nil power for .251, got %+v", partialOut)
	}
}

func TestFreeIPMIParsers(t *testing.T) {
	csvOut := `1,CPU1 Temp,Temperature,Nominal,62.00,C,'OK'
2,FAN1,Fan,Critical,0.00,RPM,'Lower Critical'
3,Inlet Temp,Temperature,Nominal,22.50,C,'OK'`
	sensors := parseFreeIPMISensors(csvOut)
	if len(sensors) != 3 {
		t.Fatalf("expected 3 sensors, got %d", len(sensors))
	}
	if sensors[0].Category != model.CategoryTemperature || sensors[0].State != model.SensorStateOK || *sensors[0].Value != 62.0 {
		t.Fatalf("unexpected first sensor: %+v", sensors[0])
	}
	if sensors[1].Category != model.CategoryFan || sensors[1].State != model.SensorStateCritical {
		t.Fatalf("unexpected fan sensor: %+v", sensors[1])
	}

	dcmi := "Current Power                        : 318 Watts\nMinimum Power over sampling duration : 290 Watts"
	pw := parseDCMIPower(dcmi)
	if pw == nil || *pw != 318 {
		t.Fatalf("expected DCMI power 318, got %v", pw)
	}

	if st := parseChassisPowerState("System Power         : on\nPower Overload       : false"); st != model.PowerOn {
		t.Fatalf("expected power on, got %s", st)
	}
	if st := parseChassisPowerState("System Power         : off"); st != model.PowerOff {
		t.Fatalf("expected power off, got %s", st)
	}
}
