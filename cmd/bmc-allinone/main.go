package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ion-lgb/bmc-monitor/internal/alert"
	"github.com/ion-lgb/bmc-monitor/internal/api"
	"github.com/ion-lgb/bmc-monitor/internal/auth"
	"github.com/ion-lgb/bmc-monitor/internal/bus"
	"github.com/ion-lgb/bmc-monitor/internal/collector"
	"github.com/ion-lgb/bmc-monitor/internal/config"
	"github.com/ion-lgb/bmc-monitor/internal/crypto"
	"github.com/ion-lgb/bmc-monitor/internal/ingest"
	"github.com/ion-lgb/bmc-monitor/internal/model"
	"github.com/ion-lgb/bmc-monitor/internal/store"
)

type directStoreTargetSource struct {
	st *store.Store
}

func (d *directStoreTargetSource) FetchTargets(ctx context.Context, zone string) ([]model.CollectorTarget, error) {
	return d.st.ListCollectorTargets(ctx, zone)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	dsn := config.Env("DATABASE_URL", "postgres://bmc:bmcpass@localhost:5432/bmc_monitor?sslmode=disable")
	natsURL := config.Env("NATS_URL", "nats://localhost:4222")
	masterKey := config.Env("MASTER_KEY", "dev-insecure-master-key-change-me")
	listenAddr := config.Env("LISTEN_ADDR", ":8080")
	staticDir := config.Env("STATIC_DIR", "")
	zone := config.Env("COLLECTOR_ZONE", "default-zone")
	seedCount := config.EnvInt("SEED_MOCK_SERVERS", 0)
	adminUser := config.Env("ADMIN_USER", "admin")
	adminPass := config.Env("ADMIN_PASSWORD", "admin123")
	cookieSecure := strings.EqualFold(config.Env("COOKIE_SECURE", "false"), "true")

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
	if err := st.EnsureDefaultAlertRules(ctx); err != nil {
		slog.Warn("初始化默认告警规则失败", "err", err)
	}
	if err := st.EnsureBootstrapAdmin(ctx, adminUser, adminPass); err != nil {
		slog.Error("初始化管理员账号失败", "err", err)
		os.Exit(1)
	}

	if seedCount > 0 {
		seedMockServers(ctx, st, seedCount)
	}

	b, err := bus.Connect(ctx, natsURL)
	if err != nil {
		slog.Error("连接 NATS 失败", "err", err)
		os.Exit(1)
	}
	defer b.Close()

	var wg sync.WaitGroup

	// 1) 启动 Ingester（TELEMETRY + SEL）
	ing := ingest.New(b, st)
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := ing.Run(ctx); err != nil {
			slog.Error("Ingester 异常退出", "err", err)
		}
	}()

	// 2) 启动内置告警引擎 Alerter
	alerter := alert.NewEngine(b, st)
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := alerter.Run(ctx); err != nil {
			slog.Error("Alerter 异常退出", "err", err)
		}
	}()

	// 3) 启动内置本地 Collector
	sched := collector.NewScheduler(collector.Config{
		CollectorID:    "col-allinone-local",
		Zone:           zone,
		MaxConcurrency: 32,
		SyncInterval:   15 * time.Second,
		AssetInterval:  1 * time.Hour,
	}, b, &directStoreTargetSource{st: st})
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := sched.Run(ctx); err != nil {
			slog.Error("Collector 异常退出", "err", err)
		}
	}()

	// 4) 启动 API + 静态前端
	srv := api.New(st, b, api.Options{
		StaticDir:    staticDir,
		Tokens:       auth.NewTokenManager(masterKey, 24*time.Hour),
		CookieSecure: cookieSecure,
	})
	httpSrv := &http.Server{
		Addr:              listenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutCtx)
	}()

	slog.Info("bmc-allinone 已启动（API + Ingester + Alerter + Collector）", "addr", listenAddr, "zone", zone, "admin_user", adminUser)
	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		slog.Error("HTTP 服务异常退出", "err", err)
		os.Exit(1)
	}
	wg.Wait()
}

func seedMockServers(ctx context.Context, st *store.Store, count int) {
	existing, err := st.ListServers(ctx, nil, "")
	if err != nil || len(existing) > 0 {
		return
	}
	zones, err := st.ListZones(ctx)
	if err != nil || len(zones) == 0 {
		return
	}
	racks, _ := st.ListRacks(ctx, nil)
	zoneID := zones[0].ID

	var ips []string
	for i := 1; i <= count; i++ {
		switch {
		case count >= 4 && i == count:
			ips = append(ips, "10.20.0.250") // 模拟失联
		case count >= 3 && i == count-1:
			ips = append(ips, "10.20.0.251") // 模拟无 DCMI 功耗读数（部分异常）
		default:
			ips = append(ips, fmt.Sprintf("10.20.0.%d", 10+i))
		}
	}

	for idx, ip := range ips {
		var rackID *model.Rack
		if len(racks) > 0 {
			rackID = &racks[0]
		}
		uPos := 2 + idx*2
		in := store.UpsertServerInput{
			ZoneID:            zoneID,
			UPos:              &uPos,
			Hostname:          fmt.Sprintf("gpu-node-%02d", idx+1),
			BMCIP:             ip,
			Username:          "admin",
			Password:          "mock-password",
			ProtocolMode:      model.ProtocolMock,
			IPMIDriver:        "LAN_2_0",
			IPMIPrivilege:     "administrator",
			Authcap:           true,
			EnabledCollectors: []string{"ipmi", "dcmi", "bmc", "chassis"},
			Tags:              map[string]string{"env": "demo", "role": "compute"},
			Enabled:           true,
		}
		if rackID != nil {
			in.RackID = &rackID.ID
		}
		if _, err := st.CreateServer(ctx, in); err != nil {
			slog.Warn("写入仿真种子服务器失败", "ip", ip, "err", err)
		}
	}
	slog.Info("已初始化 Mock 仿真服务器", "count", len(ips))
}
