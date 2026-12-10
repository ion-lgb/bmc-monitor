package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/ion-lgb/bmc-monitor/internal/bus"
	"github.com/ion-lgb/bmc-monitor/internal/model"
	"github.com/ion-lgb/bmc-monitor/internal/store"
)

// Ingester 负责从 NATS JetStream 并行拉取遥测流（TELEMETRY）与事件流（SEL）并微批写入 TimescaleDB。
type Ingester struct {
	bus       *bus.Client
	store     *store.Store
	batchSize int
	maxWait   time.Duration
}

func New(b *bus.Client, st *store.Store) *Ingester {
	return &Ingester{
		bus:       b,
		store:     st,
		batchSize: 128,
		maxWait:   1 * time.Second,
	}
}

// Run 并发启动遥测消费与 SEL 事件消费循环，直至 ctx 取消。
func (i *Ingester) Run(ctx context.Context) error {
	telCons, err := i.bus.EnsureIngesterConsumer(ctx)
	if err != nil {
		return err
	}
	selCons, err := i.bus.EnsureSELConsumer(ctx)
	if err != nil {
		return err
	}

	slog.Info("bmc-ingester 已启动",
		"telemetry_consumer", bus.IngesterConsumer,
		"sel_consumer", bus.IngesterSELConsumer,
		"batch_size", i.batchSize,
	)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		i.consumeTelemetry(ctx, telCons)
	}()
	go func() {
		defer wg.Done()
		i.consumeSEL(ctx, selCons)
	}()
	wg.Wait()
	return nil
}

func (i *Ingester) consumeTelemetry(ctx context.Context, cons jetstream.Consumer) {
	for {
		if ctx.Err() != nil {
			return
		}
		msgs, err := cons.Fetch(i.batchSize, jetstream.FetchMaxWait(i.maxWait))
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				continue
			}
			slog.Warn("从 JetStream 拉取遥测消息失败，稍后重试", "err", err)
			time.Sleep(1 * time.Second)
			continue
		}

		var (
			batches []model.TelemetryBatch
			rawMsgs []jetstream.Msg
		)
		for m := range msgs.Messages() {
			var b model.TelemetryBatch
			if err := json.Unmarshal(m.Data(), &b); err != nil {
				slog.Warn("丢弃格式非法的遥测消息", "subject", m.Subject(), "err", err)
				_ = m.Term()
				continue
			}
			batches = append(batches, b)
			rawMsgs = append(rawMsgs, m)
		}
		if err := msgs.Error(); err != nil && !errors.Is(err, context.DeadlineExceeded) {
			slog.Debug("TELEMETRY Fetch 批次结束提示", "err", err)
		}

		if len(batches) == 0 {
			continue
		}

		writeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		err = i.store.IngestTelemetryBatches(writeCtx, batches)
		cancel()
		if err != nil {
			slog.Error("批量写入 TimescaleDB 失败，将 NAK 重试", "count", len(batches), "err", err)
			for _, m := range rawMsgs {
				_ = m.NakWithDelay(3 * time.Second)
			}
			continue
		}

		for _, m := range rawMsgs {
			_ = m.Ack()
		}
	}
}

func (i *Ingester) consumeSEL(ctx context.Context, cons jetstream.Consumer) {
	for {
		if ctx.Err() != nil {
			return
		}
		msgs, err := cons.Fetch(64, jetstream.FetchMaxWait(i.maxWait))
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				continue
			}
			slog.Warn("从 JetStream 拉取 SEL 消息失败，稍后重试", "err", err)
			time.Sleep(1 * time.Second)
			continue
		}

		var (
			batches []model.SELBatch
			rawMsgs []jetstream.Msg
		)
		for m := range msgs.Messages() {
			var b model.SELBatch
			if err := json.Unmarshal(m.Data(), &b); err != nil {
				slog.Warn("丢弃格式非法的 SEL 消息", "subject", m.Subject(), "err", err)
				_ = m.Term()
				continue
			}
			batches = append(batches, b)
			rawMsgs = append(rawMsgs, m)
		}
		if err := msgs.Error(); err != nil && !errors.Is(err, context.DeadlineExceeded) {
			slog.Debug("SEL Fetch 批次结束提示", "err", err)
		}

		if len(batches) == 0 {
			continue
		}

		writeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		err = i.store.IngestSELBatches(writeCtx, batches)
		cancel()
		if err != nil {
			slog.Error("批量写入 SEL 事件失败，将 NAK 重试", "count", len(batches), "err", err)
			for _, m := range rawMsgs {
				_ = m.NakWithDelay(3 * time.Second)
			}
			continue
		}

		for _, m := range rawMsgs {
			_ = m.Ack()
		}
	}
}
