package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ion-lgb/bmc-monitor/internal/api"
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

	b, err := bus.Connect(ctx, natsURL)
	if err != nil {
		slog.Error("连接 NATS 失败", "err", err)
		os.Exit(1)
	}
	defer b.Close()

	srv := api.New(st, b, staticDir)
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

	slog.Info("bmc-api 已启动", "addr", listenAddr)
	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		slog.Error("HTTP 服务异常退出", "err", err)
		os.Exit(1)
	}
}
