package migrate

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseV1Files(t *testing.T) {
	dir := t.TempDir()
	ipmiPath := filepath.Join(dir, "ipmi.yml")
	targetsPath := filepath.Join(dir, "bmc-targets.json")

	ipmiYAML := `
modules:
  ip_192_168_0_79:
    user: admin
    pass: "s3cr3t!"
    privilege: administrator
    driver: LAN_2_0
    collectors: [ipmi, dcmi, bmc, chassis]
    workaround_flags: [authcap]
  ip_192_168_0_80:
    user: root
    pass: "oldpass"
    privilege: operator
    driver: LAN
    collectors: [ipmi, bmc]
  ip_orphan_99:
    user: unused
    pass: unused
`
	targetsJSON := `[
  {"targets": ["192.168.0.79"], "labels": {"bmc_module": "ip_192_168_0_79"}},
  {"targets": ["192.168.0.80"], "labels": {"bmc_module": "ip_192_168_0_80"}},
  {"targets": ["192.168.0.81"], "labels": {"bmc_module": "ip_192_168_0_81"}}
]`

	if err := os.WriteFile(ipmiPath, []byte(ipmiYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(targetsPath, []byte(targetsJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	servers, err := ParseV1Files(ipmiPath, targetsPath)
	if err != nil {
		t.Fatalf("ParseV1Files error: %v", err)
	}
	if len(servers) != 3 {
		t.Fatalf("expected 3 targets (ignoring orphan), got %d", len(servers))
	}
	if servers[0].BMCIP != "192.168.0.79" || !servers[0].Authcap || servers[0].Password != "s3cr3t!" {
		t.Fatalf("unexpected first server: %+v", servers[0])
	}
	if servers[1].BMCIP != "192.168.0.80" || servers[1].Authcap || servers[1].Driver != "LAN" || servers[1].Privilege != "operator" {
		t.Fatalf("unexpected second server: %+v", servers[1])
	}
	if servers[2].Warning == "" {
		t.Fatalf("expected missing credential warning on 192.168.0.81")
	}
}
