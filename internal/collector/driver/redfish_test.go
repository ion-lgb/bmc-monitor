package driver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/ion-lgb/bmc-monitor/internal/model"
)

func TestRedfishDriverCollectAndSEL(t *testing.T) {
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "admin" || pass != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/redfish/v1":
			_, _ = w.Write([]byte(`{
				"Systems": {"@odata.id": "/redfish/v1/Systems"},
				"Chassis": {"@odata.id": "/redfish/v1/Chassis"},
				"Managers": {"@odata.id": "/redfish/v1/Managers"}
			}`))
		case "/redfish/v1/Systems":
			_, _ = w.Write([]byte(`{"Members": [{"@odata.id": "/redfish/v1/Systems/1"}]}`))
		case "/redfish/v1/Systems/1":
			_, _ = w.Write([]byte(`{
				"Manufacturer": "Dell Inc.",
				"Model": "PowerEdge R760",
				"SerialNumber": "DL-998877",
				"BiosVersion": "2.4.1",
				"PowerState": "On",
				"ProcessorSummary": {"Count": 2, "Model": "Intel Xeon Platinum 8468"},
				"MemorySummary": {"TotalSystemMemoryGiB": 512},
				"PCIeDevices": [{"@odata.id": "/redfish/v1/Systems/1/PCIe/1"}]
			}`))
		case "/redfish/v1/Chassis":
			_, _ = w.Write([]byte(`{"Members": [{"@odata.id": "/redfish/v1/Chassis/1"}]}`))
		case "/redfish/v1/Chassis/1":
			_, _ = w.Write([]byte(`{
				"Thermal": {"@odata.id": "/redfish/v1/Chassis/1/Thermal"},
				"Power": {"@odata.id": "/redfish/v1/Chassis/1/Power"}
			}`))
		case "/redfish/v1/Chassis/1/Thermal":
			_, _ = w.Write([]byte(`{
				"Temperatures": [
					{"Name": "Inlet Temp", "ReadingCelsius": 21.5, "Status": {"State": "Enabled", "Health": "OK"}},
					{"Name": "CPU1 Temp", "ReadingCelsius": 66.0, "Status": {"State": "Enabled", "Health": "OK"}}
				],
				"Fans": [
					{"Name": "Fan1", "Reading": 5200, "ReadingUnits": "RPM", "Status": {"State": "Enabled", "Health": "OK"}}
				]
			}`))
		case "/redfish/v1/Chassis/1/Power":
			_, _ = w.Write([]byte(`{
				"PowerControl": [{"Name": "System Power", "PowerConsumedWatts": 540.5}],
				"Voltages": [{"Name": "System 12V", "ReadingVolts": 12.05, "Status": {"State": "Enabled", "Health": "OK"}}],
				"PowerSupplies": [
					{"Name": "PSU1", "PowerInputWatts": 300, "PowerOutputWatts": 276, "Status": {"State": "Enabled", "Health": "OK"}}
				]
			}`))
		case "/redfish/v1/Managers":
			_, _ = w.Write([]byte(`{"Members": [{"@odata.id": "/redfish/v1/Managers/iDRAC"}]}`))
		case "/redfish/v1/Managers/iDRAC":
			_, _ = w.Write([]byte(`{
				"FirmwareVersion": "7.10.50.00",
				"LogServices": {"@odata.id": "/redfish/v1/Managers/iDRAC/LogServices"}
			}`))
		case "/redfish/v1/Managers/iDRAC/LogServices":
			_, _ = w.Write([]byte(`{"Members": [{"@odata.id": "/redfish/v1/Managers/iDRAC/LogServices/Sel"}]}`))
		case "/redfish/v1/Managers/iDRAC/LogServices/Sel":
			_, _ = w.Write([]byte(`{"Id": "Sel", "Name": "SEL Log", "Entries": {"@odata.id": "/redfish/v1/Managers/iDRAC/LogServices/Sel/Entries"}}`))
		case "/redfish/v1/Managers/iDRAC/LogServices/Sel/Entries":
			_, _ = w.Write([]byte(`{"Members": [
				{"Id": "41", "Created": "2026-12-09T10:00:00Z", "Severity": "Warning", "SensorType": "Memory", "Message": "DIMM A1 ECC error"},
				{"Id": "42", "Created": "2026-12-09T10:05:00Z", "Severity": "Critical", "SensorType": "Fan", "Message": "Fan2 RPM critical"}
			]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	drv := NewRedfishDriver()
	drv.baseOverride = ts.URL

	target := model.CollectorTarget{
		ServerID: uuid.New(),
		BMCIP:    "10.0.0.10",
		Username: "admin",
		Password: "secret",
	}

	out, err := drv.Collect(context.Background(), target, true)
	if err != nil {
		t.Fatalf("Redfish Collect error: %v", err)
	}
	if out.Status != model.StatusUp || out.PowerState != model.PowerOn {
		t.Fatalf("expected up/on, got %s/%s", out.Status, out.PowerState)
	}
	if out.TotalPowerWatts == nil || *out.TotalPowerWatts != 540.5 {
		t.Fatalf("expected 540.5W, got %v", out.TotalPowerWatts)
	}
	if out.Asset == nil || out.Asset.Model != "PowerEdge R760" || out.Asset.BMCFirmware != "7.10.50.00" || out.Asset.MemoryTotalGB != 512 {
		t.Fatalf("unexpected asset: %+v", out.Asset)
	}
	// 2 temps + 1 fan + 1 voltage + 1 PSU discrete + 1 PSU efficiency = 6 sensors
	if len(out.Sensors) != 6 {
		t.Fatalf("expected 6 sensors, got %d: %+v", len(out.Sensors), out.Sensors)
	}

	// 测试 SEL 增量拉取
	events, err := drv.CollectSEL(context.Background(), target, "41")
	if err != nil {
		t.Fatalf("CollectSEL error: %v", err)
	}
	if len(events) != 1 || events[0].RecordID != "42" || events[0].Severity != "critical" {
		t.Fatalf("expected only record 42 critical, got %+v", events)
	}
}

func TestFallbackDriverChain(t *testing.T) {
	// 第一个驱动模拟 Redfish 不可达，自动回退到 MockDriver
	rf := NewRedfishDriver()
	rf.baseOverride = "https://127.0.0.1:1"
	fb := NewFallbackDriver(model.ProtocolAuto, rf, NewMockDriver())

	target := model.CollectorTarget{
		ServerID: uuid.New(),
		BMCIP:    "10.20.0.15",
		Username: "admin",
		Password: "pw",
	}
	out, err := fb.Collect(context.Background(), target, true)
	if err != nil {
		t.Fatalf("unexpected fallback error: %v", err)
	}
	if out.Status != model.StatusUp || out.ProtocolUsed != model.ProtocolMock {
		t.Fatalf("expected fallback to mock up, got status=%s proto=%s", out.Status, out.ProtocolUsed)
	}

	sel, err := fb.CollectSEL(context.Background(), target, "")
	if err != nil || len(sel) < 2 {
		t.Fatalf("expected SEL fallback to succeed, err=%v len=%d", err, len(sel))
	}
}

func TestParseFreeIPMISEL(t *testing.T) {
	raw := `10,Dec-09-2026,10:00:00,PSU1,Power Supply,Nominal,Presence detected
11,Dec-09-2026,10:05:00,FAN2,Fan,Critical,Lower Critical going low`
	target := model.CollectorTarget{ServerID: uuid.New()}
	events := parseFreeIPMISEL(target, raw, "10")
	if len(events) != 1 {
		t.Fatalf("expected 1 incremental event (>10), got %d", len(events))
	}
	if events[0].RecordID != "11" || events[0].Severity != "critical" {
		t.Fatalf("unexpected SEL event: %+v", events[0])
	}
}
