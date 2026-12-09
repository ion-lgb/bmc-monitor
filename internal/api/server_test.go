package api

import (
	"testing"

	"github.com/google/uuid"
)

func TestValidateIP(t *testing.T) {
	if ip, ok := ValidateIP(" 10.20.30.40 "); !ok || ip != "10.20.30.40" {
		t.Fatalf("expected valid IPv4, got %q %v", ip, ok)
	}
	if ip, ok := ValidateIP("::1"); !ok || ip != "::1" {
		t.Fatalf("expected valid IPv6, got %q %v", ip, ok)
	}
	for _, bad := range []string{"", "not-an-ip", "10.0.0.999", `10.0.0.1"; rm -rf /`} {
		if _, ok := ValidateIP(bad); ok {
			t.Fatalf("expected %q to be rejected", bad)
		}
	}
}

func TestParseAndValidateServerPayload(t *testing.T) {
	zid := uuid.New().String()

	in, msg := parseAndValidateServerPayload(serverPayload{
		ZoneID:        zid,
		BMCIP:         "192.168.10.20",
		Username:      "admin",
		Password:      "secret",
		ProtocolMode:  "mock",
		IPMIDriver:    "LAN_2_0",
		IPMIPrivilege: "administrator",
	}, true)
	if msg != "" {
		t.Fatalf("unexpected error: %s", msg)
	}
	if !in.Authcap || !in.Enabled || len(in.EnabledCollectors) != 4 {
		t.Fatalf("unexpected defaults: %+v", in)
	}

	// 非法枚举必须被拒绝
	_, msg = parseAndValidateServerPayload(serverPayload{
		ZoneID:       zid,
		BMCIP:        "192.168.10.20",
		Username:     "admin",
		Password:     "secret",
		ProtocolMode: "telnet",
	}, true)
	if msg == "" {
		t.Fatalf("expected invalid protocol_mode error")
	}

	_, msg = parseAndValidateServerPayload(serverPayload{
		ZoneID:            zid,
		BMCIP:             "192.168.10.20",
		Username:          "admin",
		Password:          "secret",
		EnabledCollectors: []string{"ipmi", "evil_exec"},
	}, true)
	if msg == "" {
		t.Fatalf("expected invalid collector error")
	}
}
