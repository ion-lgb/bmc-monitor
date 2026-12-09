package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ion-lgb/bmc-monitor/internal/bus"
	"github.com/ion-lgb/bmc-monitor/internal/collector"
	"github.com/ion-lgb/bmc-monitor/internal/config"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	hostname, _ := os.Hostname()
	collectorID := config.Env("COLLECTOR_ID", "col-"+hostname)
	zone := config.Env("COLLECTOR_ZONE", "default-zone")
	natsURL := config.Env("NATS_URL", "nats://localhost:4222")
	apiURL := config.Env("API_URL", "http://localhost:8080")
	zoneToken := config.Env("ZONE_TOKEN", "")
	maxConc := config.EnvInt("MAX_CONCURRENCY", 32)

	b, err := bus.Connect(ctx, natsURL)
	if err != nil {
		slog.Error("连接 NATS 失败", "err", err)
		os.Exit(1)
	}
	defer b.Close()

	src := &collector.HTTPTargetSource{
		APIBaseURL: apiURL,
		ZoneToken:  zoneToken,
	}
	sched := collector.NewScheduler(collector.Config{
		CollectorID:    collectorID,
		Zone:           zone,
		MaxConcurrency: maxConc,
		SyncInterval:   30 * time.Second,
		AssetInterval:  1 * time.Hour,
	}, b, src)

	if err := sched.Run(ctx); err != nil {
		slog.Error("bmc-collector 异常退出", "err", err)
		os.Exit(1)
	}
}
