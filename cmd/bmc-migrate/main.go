package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/ion-lgb/bmc-monitor/internal/config"
	"github.com/ion-lgb/bmc-monitor/internal/crypto"
	"github.com/ion-lgb/bmc-monitor/internal/migrate"
	"github.com/ion-lgb/bmc-monitor/internal/model"
	"github.com/ion-lgb/bmc-monitor/internal/store"
)

func main() {
	var (
		ipmiPath     = flag.String("ipmi", "ipmi_exporter/ipmi.yml", "v1 ipmi.yml 文件路径")
		targetsPath  = flag.String("targets", "prometheus/targets/bmc-targets.json", "v1 bmc-targets.json 文件路径")
		zoneName     = flag.String("zone", "default-zone", "导入到 v2 的目标采集 Zone 名称")
		protocolMode = flag.String("protocol", model.ProtocolAuto, "导入后使用的采集协议模式 (auto/ipmi_go/ipmi_freeipmi/redfish)")
		dryRun       = flag.Bool("dry-run", false, "仅解析与预览，不写入数据库")
	)
	flag.Parse()

	servers, err := migrate.ParseV1Files(*ipmiPath, *targetsPath)
	if err != nil {
		slog.Error("解析 v1 配置文件失败", "err", err)
		os.Exit(1)
	}

	fmt.Printf("从 v1 配置文件共解析出 %d 台服务器：\n", len(servers))
	for i, s := range servers {
		status := "ready"
		if s.Warning != "" {
			status = "SKIP (" + s.Warning + ")"
		}
		fmt.Printf("  %2d. %-15s user=%-10s driver=%-7s priv=%-13s authcap=%-5v [%s]\n",
			i+1, s.BMCIP, s.Username, s.Driver, s.Privilege, s.Authcap, status)
	}

	if *dryRun {
		fmt.Println("\n--dry-run 模式结束，未写入数据库。")
		return
	}

	ctx := context.Background()
	dsn := config.Env("DATABASE_URL", "postgres://bmc:bmcpass@localhost:5432/bmc_monitor?sslmode=disable")
	masterKey := config.Env("MASTER_KEY", "dev-insecure-master-key-change-me")

	cipher, err := crypto.NewCipher(masterKey, 1)
	if err != nil {
		slog.Error("初始化加密器失败", "err", err)
		os.Exit(1)
	}

	st, err := store.New(ctx, dsn, cipher)
	if err != nil {
		slog.Error("连接数据库失败", "err", err)
		os.Exit(1)
	}
	defer st.Close()

	if err := st.Migrate(ctx); err != nil {
		slog.Error("执行数据库迁移失败", "err", err)
		os.Exit(1)
	}

	zones, err := st.ListZones(ctx)
	if err != nil {
		slog.Error("查询 Zone 列表失败", "err", err)
		os.Exit(1)
	}
	var targetZone *model.Zone
	for i := range zones {
		if zones[i].Name == *zoneName {
			targetZone = &zones[i]
			break
		}
	}
	if targetZone == nil {
		slog.Error("目标 Zone 不存在，请先在 v2 中创建", "zone", *zoneName)
		os.Exit(1)
	}

	imported, skipped, failed := 0, 0, 0
	for _, s := range servers {
		if s.Warning != "" {
			skipped++
			continue
		}
		_, err := st.CreateServer(ctx, store.UpsertServerInput{
			ZoneID:            targetZone.ID,
			Hostname:          "v1-" + strings.ReplaceAll(s.BMCIP, ".", "-"),
			BMCIP:             s.BMCIP,
			Username:          s.Username,
			Password:          s.Password,
			ProtocolMode:      *protocolMode,
			IPMIDriver:        s.Driver,
			IPMIPrivilege:     s.Privilege,
			Authcap:           s.Authcap,
			EnabledCollectors: s.EnabledCollectors,
			Tags:              map[string]string{"migrated_from": "v1"},
			Enabled:           true,
		})
		if err != nil {
			if strings.Contains(err.Error(), "duplicate") || strings.Contains(err.Error(), "unique") {
				fmt.Printf("  [跳过] %s 已存在于 v2 数据库\n", s.BMCIP)
				skipped++
				continue
			}
			fmt.Printf("  [失败] %s: %v\n", s.BMCIP, err)
			failed++
			continue
		}
		imported++
	}

	fmt.Printf("\n迁移完成：成功导入 %d 台（凭据已 AES-256-GCM 加密入库），跳过 %d 台，失败 %d 台。\n", imported, skipped, failed)
	if failed > 0 {
		os.Exit(1)
	}
}
