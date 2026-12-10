package migrate

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// V1Server 是从 v1 的 ipmi.yml + bmc-targets.json 解析出的单台服务器定义。
type V1Server struct {
	BMCIP             string
	Username          string
	Password          string
	Privilege         string
	Driver            string
	Authcap           bool
	EnabledCollectors []string
	Warning           string
}

type v1IPMIConfig struct {
	Modules map[string]struct {
		User            string   `yaml:"user"`
		Pass            string   `yaml:"pass"`
		Privilege       string   `yaml:"privilege"`
		Driver          string   `yaml:"driver"`
		Collectors      []string `yaml:"collectors"`
		WorkaroundFlags []string `yaml:"workaround_flags"`
	} `yaml:"modules"`
}

type v1TargetEntry struct {
	Targets []string          `json:"targets"`
	Labels  map[string]string `json:"labels"`
}

// ParseV1Files 读取 v1 的 ipmi.yml 与 bmc-targets.json，还原与 v1 bmc-manager 完全一致的服务器清单。
// 以 bmc-targets.json 为准，忽略 ipmi.yml 中的孤儿 module（与 v1 load_servers 语义一致）。
func ParseV1Files(ipmiConfigPath, targetsPath string) ([]V1Server, error) {
	ipmiBytes, err := os.ReadFile(ipmiConfigPath)
	if err != nil {
		return nil, fmt.Errorf("读取 %s 失败: %w", ipmiConfigPath, err)
	}
	var ipmiCfg v1IPMIConfig
	if err := yaml.Unmarshal(ipmiBytes, &ipmiCfg); err != nil {
		return nil, fmt.Errorf("解析 %s YAML 失败: %w", ipmiConfigPath, err)
	}

	targetBytes, err := os.ReadFile(targetsPath)
	if err != nil {
		return nil, fmt.Errorf("读取 %s 失败: %w", targetsPath, err)
	}
	var entries []v1TargetEntry
	if strings.TrimSpace(string(targetBytes)) != "" {
		if err := json.Unmarshal(targetBytes, &entries); err != nil {
			return nil, fmt.Errorf("解析 %s JSON 失败: %w", targetsPath, err)
		}
	}

	var out []V1Server
	seenIP := map[string]bool{}
	for _, entry := range entries {
		if len(entry.Targets) == 0 {
			continue
		}
		rawIP := strings.TrimSpace(entry.Targets[0])
		addr, err := netip.ParseAddr(rawIP)
		if err != nil {
			return nil, fmt.Errorf("targets.json 中存在非法 IP %q: %w", rawIP, err)
		}
		ip := addr.String()
		if seenIP[ip] {
			continue
		}
		seenIP[ip] = true

		modName := ""
		if entry.Labels != nil {
			modName = strings.TrimSpace(entry.Labels["bmc_module"])
		}
		if modName == "" {
			modName = "ip_" + strings.ReplaceAll(ip, ".", "_")
		}

		mod, exists := ipmiCfg.Modules[modName]
		srv := V1Server{
			BMCIP:             ip,
			Username:          strings.TrimSpace(mod.User),
			Password:          mod.Pass,
			Privilege:         defaultStr(mod.Privilege, "administrator"),
			Driver:            defaultStr(mod.Driver, "LAN_2_0"),
			Authcap:           slices.Contains(mod.WorkaroundFlags, "authcap"),
			EnabledCollectors: mod.Collectors,
		}
		if len(srv.EnabledCollectors) == 0 {
			srv.EnabledCollectors = []string{"ipmi", "dcmi", "bmc", "chassis"}
		}
		if !exists {
			srv.Warning = fmt.Sprintf("ipmi.yml 中未找到对应的 module %q，缺少凭据", modName)
		} else if srv.Username == "" || srv.Password == "" {
			srv.Warning = fmt.Sprintf("module %q 用户名或密码为空", modName)
		}
		out = append(out, srv)
	}
	return out, nil
}

func defaultStr(v, fallback string) string {
	if strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return fallback
}
