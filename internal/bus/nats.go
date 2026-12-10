package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/ion-lgb/bmc-monitor/internal/model"
)

const (
	StreamTelemetry     = "TELEMETRY"
	SubjectTelemetry    = "bmc.telemetry.>"
	StreamSEL           = "SEL"
	SubjectSEL          = "bmc.sel.>"
	KVCollectorBucket   = "collector_registry"
	CollectorTTL        = 25 * time.Second
	IngesterConsumer    = "ingester-telemetry"
	IngesterSELConsumer = "ingester-sel"
	ProbeSubjectPrefix  = "bmc.cmd."
)

// Client 封装 NATS Core + JetStream + KV 操作。
type Client struct {
	nc *nats.Conn
	js jetstream.JetStream
	kv jetstream.KeyValue
}

// Connect 连接 NATS 并初始化 JetStream 流与采集器注册表 KV。
func Connect(ctx context.Context, url string) (*Client, error) {
	nc, err := nats.Connect(
		url,
		nats.Name("bmc-monitor"),
		nats.ReconnectWait(2*time.Second),
		nats.MaxReconnects(-1),
	)
	if err != nil {
		return nil, fmt.Errorf("连接 NATS 失败 (%s): %w", url, err)
	}

	js, err := jetstream.New(nc)
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("初始化 JetStream 失败: %w", err)
	}

	c := &Client{nc: nc, js: js}
	if err := c.ensureInfra(ctx); err != nil {
		nc.Close()
		return nil, err
	}
	return c, nil
}

func (c *Client) ensureInfra(ctx context.Context) error {
	_, err := c.js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:      StreamTelemetry,
		Subjects:  []string{SubjectTelemetry},
		Retention: jetstream.LimitsPolicy,
		MaxAge:    6 * time.Hour,
		MaxBytes:  2 * 1024 * 1024 * 1024, // 2GB 缓冲，防 DB 短暂维护丢数据
		Storage:   jetstream.FileStorage,
	})
	if err != nil {
		return fmt.Errorf("初始化 JetStream TELEMETRY 流失败: %w", err)
	}

	_, err = c.js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:      StreamSEL,
		Subjects:  []string{SubjectSEL},
		Retention: jetstream.LimitsPolicy,
		MaxAge:    24 * time.Hour,
		MaxBytes:  1 * 1024 * 1024 * 1024, // 1GB SEL 缓冲
		Storage:   jetstream.FileStorage,
	})
	if err != nil {
		return fmt.Errorf("初始化 JetStream SEL 流失败: %w", err)
	}

	kv, err := c.js.CreateOrUpdateKeyValue(ctx, jetstream.KeyValueConfig{
		Bucket:  KVCollectorBucket,
		TTL:     CollectorTTL,
		Storage: jetstream.MemoryStorage,
	})
	if err != nil {
		return fmt.Errorf("初始化 collector_registry KV 失败: %w", err)
	}
	c.kv = kv
	return nil
}

// Close 优雅关闭 NATS 连接。
func (c *Client) Close() {
	if c.nc != nil {
		_ = c.nc.Drain()
		c.nc.Close()
	}
}

// Healthy 检查 NATS 连接是否正常。
func (c *Client) Healthy() bool {
	return c.nc != nil && c.nc.IsConnected()
}

// PublishTelemetry 发布单台主机的遥测批次到 JetStream。
func (c *Client) PublishTelemetry(ctx context.Context, batch model.TelemetryBatch) error {
	payload, err := json.Marshal(batch)
	if err != nil {
		return err
	}
	subject := fmt.Sprintf("bmc.telemetry.%s.%s", sanitizeToken(batch.Zone), batch.ServerID.String())
	_, err = c.js.Publish(ctx, subject, payload)
	return err
}

// EnsureIngesterConsumer 获取或创建供 bmc-ingester 使用的持久化 Pull Consumer。
func (c *Client) EnsureIngesterConsumer(ctx context.Context) (jetstream.Consumer, error) {
	return c.js.CreateOrUpdateConsumer(ctx, StreamTelemetry, jetstream.ConsumerConfig{
		Durable:       IngesterConsumer,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       30 * time.Second,
		MaxAckPending: 4096,
		DeliverPolicy: jetstream.DeliverAllPolicy,
	})
}

// PublishSEL 发布增量 SEL 硬件事件日志批次到 JetStream。
func (c *Client) PublishSEL(ctx context.Context, batch model.SELBatch) error {
	payload, err := json.Marshal(batch)
	if err != nil {
		return err
	}
	subject := fmt.Sprintf("bmc.sel.%s.%s", sanitizeToken(batch.Zone), batch.ServerID.String())
	_, err = c.js.Publish(ctx, subject, payload)
	return err
}

// EnsureSELConsumer 获取或创建供 bmc-ingester 消费 SEL 日志的持久化 Pull Consumer。
func (c *Client) EnsureSELConsumer(ctx context.Context) (jetstream.Consumer, error) {
	return c.js.CreateOrUpdateConsumer(ctx, StreamSEL, jetstream.ConsumerConfig{
		Durable:       IngesterSELConsumer,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       30 * time.Second,
		MaxAckPending: 2048,
		DeliverPolicy: jetstream.DeliverAllPolicy,
	})
}

// EnsureAlerterConsumer 获取或创建供 bmc-alerter 评估实时遥测的持久化 Pull Consumer。
func (c *Client) EnsureAlerterConsumer(ctx context.Context) (jetstream.Consumer, error) {
	return c.js.CreateOrUpdateConsumer(ctx, StreamTelemetry, jetstream.ConsumerConfig{
		Durable:       "alerter-eval",
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       30 * time.Second,
		MaxAckPending: 4096,
		DeliverPolicy: jetstream.DeliverNewPolicy,
	})
}

// PublishRealtimeEvent 将实时告警/状态变更事件发布到 NATS Core，供 bmc-api SSE 推送给前端浏览器。
func (c *Client) PublishRealtimeEvent(ev model.RealtimeEvent) error {
	payload, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	return c.nc.Publish("bmc.events.realtime", payload)
}

// SubscribeRealtimeEvents 在 bmc-api 端订阅实时事件流。
func (c *Client) SubscribeRealtimeEvents(fn func([]byte)) (*nats.Subscription, error) {
	return c.nc.Subscribe("bmc.events.realtime", func(msg *nats.Msg) {
		fn(msg.Data)
	})
}

// PutCollectorHeartbeat 写入/续约采集器心跳到 NATS KV。
func (c *Client) PutCollectorHeartbeat(ctx context.Context, hb model.CollectorHeartbeat) error {
	hb.LastBeatAt = time.Now().UTC()
	data, err := json.Marshal(hb)
	if err != nil {
		return err
	}
	key := fmt.Sprintf("%s.%s", sanitizeToken(hb.Zone), sanitizeToken(hb.CollectorID))
	_, err = c.kv.Put(ctx, key, data)
	return err
}

// ListCollectors 列出所有活跃采集器（可选按 zone 过滤）。
func (c *Client) ListCollectors(ctx context.Context, zoneFilter string) ([]model.CollectorHeartbeat, error) {
	lister, err := c.kv.ListKeys(ctx)
	if err != nil {
		if errors.Is(err, jetstream.ErrNoKeysFound) {
			return []model.CollectorHeartbeat{}, nil
		}
		return nil, err
	}
	defer lister.Stop()

	var out []model.CollectorHeartbeat
	for key := range lister.Keys() {
		entry, err := c.kv.Get(ctx, key)
		if err != nil {
			continue
		}
		var hb model.CollectorHeartbeat
		if err := json.Unmarshal(entry.Value(), &hb); err != nil {
			continue
		}
		if zoneFilter != "" && hb.Zone != zoneFilter {
			continue
		}
		out = append(out, hb)
	}
	return out, nil
}

// ProbeSubject 返回指定 Zone 的即时探测 RPC Subject。
func ProbeSubject(zone string) string {
	return fmt.Sprintf("%s%s.probe", ProbeSubjectPrefix, sanitizeToken(zone))
}

// SubscribeProbe 在 Collector 端监听所属 Zone 的即时探测 RPC（Queue Group 负载均衡）。
func (c *Client) SubscribeProbe(zone string, handler func(context.Context, model.ProbeRequest) model.ProbeResponse) (*nats.Subscription, error) {
	subj := ProbeSubject(zone)
	queue := "probe-" + sanitizeToken(zone)
	return c.nc.QueueSubscribe(subj, queue, func(msg *nats.Msg) {
		var req model.ProbeRequest
		if err := json.Unmarshal(msg.Data, &req); err != nil {
			resp, _ := json.Marshal(model.ProbeResponse{
				OK:      false,
				Status:  model.StatusDown,
				Message: fmt.Sprintf("探测请求格式非法: %v", err),
			})
			_ = msg.Respond(resp)
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		res := handler(ctx, req)
		resp, _ := json.Marshal(res)
		_ = msg.Respond(resp)
	})
}

// RequestProbe 由 Control Plane API 发起，经 NATS 路由到目标 Zone 的在线 Collector 实测。
func (c *Client) RequestProbe(ctx context.Context, req model.ProbeRequest) (*model.ProbeResponse, error) {
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	msg, err := c.nc.RequestWithContext(ctx, ProbeSubject(req.Zone), payload)
	if err != nil {
		if errors.Is(err, nats.ErrNoResponders) {
			return nil, fmt.Errorf("Zone %q 当前没有在线的 bmc-collector，无法执行实时探测", req.Zone)
		}
		return nil, err
	}
	var resp model.ProbeResponse
	if err := json.Unmarshal(msg.Data, &resp); err != nil {
		return nil, fmt.Errorf("解析探测响应失败: %w", err)
	}
	return &resp, nil
}

// NotifyTargetsChanged 通知指定 Zone 的采集器立刻刷新目标清单。
func (c *Client) NotifyTargetsChanged(zone string) error {
	return c.nc.Publish(fmt.Sprintf("bmc.targets.changed.%s", sanitizeToken(zone)), []byte("refresh"))
}

// SubscribeTargetsChanged 订阅目标清单变更通知。
func (c *Client) SubscribeTargetsChanged(zone string, fn func()) (*nats.Subscription, error) {
	return c.nc.Subscribe(fmt.Sprintf("bmc.targets.changed.%s", sanitizeToken(zone)), func(_ *nats.Msg) {
		fn()
	})
}

func sanitizeToken(s string) string {
	s = strings.TrimSpace(s)
	repl := strings.NewReplacer(" ", "_", ".", "_", "*", "_", ">", "_", "/", "_")
	out := repl.Replace(s)
	if out == "" {
		return "default"
	}
	return out
}
