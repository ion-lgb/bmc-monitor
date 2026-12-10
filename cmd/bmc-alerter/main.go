package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/ion-lgb/bmc-monitor/internal/alert"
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

	engine := alert.NewEngine(b, st)
	if err := engine.Run(ctx); err != nil {
		slog.Error("bmc-alerter 异常退出", "err", err)
		os.Exit(1)
	}
}
