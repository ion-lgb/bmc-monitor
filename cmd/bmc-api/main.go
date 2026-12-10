package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/ion-lgb/bmc-monitor/internal/api"
	"github.com/ion-lgb/bmc-monitor/internal/auth"
	"github.com/ion-lgb/bmc-monitor/internal/bus"
	"github.com/ion-lgb/bmc-monitor/internal/config"
	"github.com/ion-lgb/bmc-monitor/internal/crypto"
	"github.com/ion-lgb/bmc-monitor/internal/store"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	dsn := config.Env("DATABASE_URL", "postgres://bmc:bmcpass@localhost:5432/bmc_monitor?sslmode=disable")
	natsURL := config.Env("NATS_URL", "nats://localhost:4222")
	masterKey := config.Env("MASTER_KEY", "dev-insecure-master-key-change-me")
	listenAddr := config.Env("LISTEN_ADDR", ":8080")
	staticDir := config.Env("STATIC_DIR", "")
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
	if adminPass == "admin123" {
		slog.Warn("当前使用默认初始密码 admin123，生产部署请务必通过 ADMIN_PASSWORD 修改并在后台重置")
	}

	b, err := bus.Connect(ctx, natsURL)
	if err != nil {
		slog.Error("连接 NATS 失败", "err", err)
		os.Exit(1)
	}
	defer b.Close()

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

	slog.Info("bmc-api 已启动", "addr", listenAddr, "cookie_secure", cookieSecure)
	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		slog.Error("HTTP 服务异常退出", "err", err)
		os.Exit(1)
	}
}
