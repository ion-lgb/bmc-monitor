package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/ion-lgb/bmc-monitor/internal/bus"
	"github.com/ion-lgb/bmc-monitor/internal/collector/driver"
	"github.com/ion-lgb/bmc-monitor/internal/collector/normalizer"
	"github.com/ion-lgb/bmc-monitor/internal/config"
	"github.com/ion-lgb/bmc-monitor/internal/crypto"
	"github.com/ion-lgb/bmc-monitor/internal/model"
	"github.com/ion-lgb/bmc-monitor/internal/store"
)

func main() {
	var (
		numServers  = flag.Int("servers", 1000, "模拟压测的服务器总数")
		numRacks    = flag.Int("racks", 25, "模拟机柜数量")
		rounds      = flag.Int("rounds", 3, "连续向 NATS 注入的全量 1000 台采集轮数")
		apiURL      = flag.String("api", "http://127.0.0.1:18080", "待测 bmc-api 地址")
		adminUser   = flag.String("user", "admin", "管理员用户名")
		adminPass   = flag.String("pass", "admin123", "管理员密码")
		reqCount    = flag.Int("requests", 40, "每个接口压测请求数")
		concurrency = flag.Int("concurrency", 8, "接口压测并发协程数")
	)
	flag.Parse()

	ctx := context.Background()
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
		slog.Error("迁移失败", "err", err)
		os.Exit(1)
	}

	b, err := bus.Connect(ctx, natsURL)
	if err != nil {
		slog.Error("连接 NATS 失败", "err", err)
		os.Exit(1)
	}
	defer b.Close()

	// 1) 准备拓扑与 N 台服务器
	seedStart := time.Now()
	servers, err := ensureBenchFleet(ctx, st, *numServers, *numRacks)
	if err != nil {
		slog.Error("初始化压测服务器失败", "err", err)
		os.Exit(1)
	}
	fmt.Printf("==> 已就绪 %d 台服务器（分布于 %d 个机柜），耗时 %s\n", len(servers), *numRacks, time.Since(seedStart).Round(time.Millisecond))

	// 2) 模拟高频遥测发布到 NATS JetStream，并等待 bmc-ingester 全部消费落库
	beforeHostRows, _, err := st.MetricRowCounts(ctx)
	if err != nil {
		slog.Error("读取 host_metrics 基线行数失败", "err", err)
		os.Exit(1)
	}
	mockDrv := driver.NewMockDriver()
	var (
		totalMsgs    int
		totalSensors int
	)
	pubStart := time.Now()
	for r := 0; r < *rounds; r++ {
		ts := time.Now().UTC().Add(-time.Duration((*rounds-1-r)*15) * time.Second)
		for _, srv := range servers {
			target := model.CollectorTarget{
				ServerID:          srv.ID,
				Zone:              srv.ZoneName,
				BMCIP:             srv.BMCIP,
				ScrapeIntervalSec: 15,
			}
			out, _ := mockDrv.Collect(ctx, target, r == 0)
			cpuH, gpuH := 0, 0
			if out.Asset != nil {
				cpuH, gpuH = out.Asset.CPUCount, out.Asset.GPUCount
			}
			norm, sum := normalizer.Normalize(out.Sensors, out.TotalPowerWatts, cpuH, gpuH)
			batch := model.TelemetryBatch{
				SchemaVersion:     1,
				CollectedAt:       ts,
				CollectorID:       "col-bench-01",
				Zone:              srv.ZoneName,
				ServerID:          srv.ID,
				BMCIP:             srv.BMCIP,
				ProtocolUsed:      out.ProtocolUsed,
				SampleIntervalSec: 15,
				Scrape: model.ScrapeInfo{
					Status:     out.Status,
					DurationMs: 120,
					PowerState: out.PowerState,
					Collectors: out.Collectors,
					Error:      out.ErrorMessage,
				},
				Summary: sum,
				Sensors: norm,
				Asset:   out.Asset,
			}
			if err := b.PublishTelemetry(ctx, batch); err != nil {
				slog.Error("发布压测消息失败", "err", err)
				os.Exit(1)
			}
			totalMsgs++
			totalSensors += len(norm)
		}
	}
	pubDur := time.Since(pubStart)
	fmt.Printf("==> 向 NATS JetStream 发布 %d 条主机遥测（%d 个传感器点），耗时 %s (%.0f msg/s)\n",
		totalMsgs, totalSensors, pubDur.Round(time.Millisecond), float64(totalMsgs)/pubDur.Seconds())

	// 等待 Ingester 消费完成（检查 host_metrics 精确增加 totalMsgs 行）
	targetHostRows := beforeHostRows + int64(totalMsgs)
	drainStart := time.Now()
	for {
		curHostRows, _, err := st.MetricRowCounts(ctx)
		if err == nil && curHostRows >= targetHostRows {
			break
		}
		if time.Since(drainStart) > 60*time.Second {
			slog.Warn("等待 Ingester 消费超时，继续执行 API 延迟基准", "current", curHostRows, "target", targetHostRows)
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	totalIngestDur := time.Since(pubStart)
	fmt.Printf("==> NATS -> Ingester COPY -> TimescaleDB 全量入库完成，总耗时 %s (吞吐: %.0f host-batch/s, %.0f sensor-rows/s)\n",
		totalIngestDur.Round(time.Millisecond),
		float64(totalMsgs)/totalIngestDur.Seconds(),
		float64(totalSensors)/totalIngestDur.Seconds(),
	)

	// 3) 登录 bmc-api 并压测核心查询接口延迟（P50 / P95 / P99）
	token, err := loginAPI(*apiURL, *adminUser, *adminPass)
	if err != nil {
		slog.Error("登录 bmc-api 失败", "err", err)
		os.Exit(1)
	}

	sampleID := servers[0].ID.String()
	endpoints := []struct {
		name string
		path string
	}{
		{"Overview Summary (1h)", "/api/v1/overview/summary?range=1h"},
		{"Overview Power Series (1h)", "/api/v1/overview/power-series?range=1h"},
		{"Servers List (1000 hosts)", "/api/v1/servers"},
		{"Rack View (25 racks / 1000 hosts)", "/api/v1/racks/view"},
		{"Server Detail Metrics (1h)", "/api/v1/servers/" + sampleID + "/metrics?range=1h"},
		{"Server Detail Sensors (1h)", "/api/v1/servers/" + sampleID + "/sensors?range=1h"},
	}

	fmt.Printf("\n=== API 查询延迟基准（%d 台主机，每接口 %d 次请求，并发 %d）===\n", len(servers), *reqCount, *concurrency)
	fmt.Printf("%-36s %8s %8s %8s %8s %8s\n", "Endpoint", "P50(ms)", "P95(ms)", "P99(ms)", "Max(ms)", "Errors")
	for _, ep := range endpoints {
		p50, p95, p99, maxMs, errs := benchEndpoint(*apiURL+ep.path, token, *reqCount, *concurrency)
		fmt.Printf("%-36s %8.1f %8.1f %8.1f %8.1f %8d\n", ep.name, p50, p95, p99, maxMs, errs)
	}
}

func ensureBenchFleet(ctx context.Context, st *store.Store, targetCount, numRacks int) ([]model.Server, error) {
	sites, err := st.ListSites(ctx)
	if err != nil || len(sites) == 0 {
		return nil, fmt.Errorf("未找到默认机房: %w", err)
	}
	zones, err := st.ListZones(ctx)
	if err != nil || len(zones) == 0 {
		return nil, fmt.Errorf("未找到默认 Zone: %w", err)
	}
	siteID := sites[0].ID
	zoneID := zones[0].ID

	racks, err := st.ListRacks(ctx, &siteID)
	if err != nil {
		return nil, err
	}
	for len(racks) < numRacks {
		name := fmt.Sprintf("R%02d", len(racks)+1)
		rk, err := st.CreateRack(ctx, siteID, name, 42, 24000)
		if err != nil {
			return nil, err
		}
		racks = append(racks, *rk)
	}

	existing, err := st.ListServers(ctx, nil, "")
	if err != nil {
		return nil, err
	}
	if len(existing) >= targetCount {
		return existing[:targetCount], nil
	}

	need := targetCount - len(existing)
	for i := 0; i < need; i++ {
		idx := len(existing) + i + 1
		// 10.100.<hi>.<lo>，避开 .0 和 .255
		hi := (idx / 240) + 1
		lo := (idx % 240) + 1
		ip := fmt.Sprintf("10.100.%d.%d", hi, lo)
		rack := racks[i%len(racks)]
		u := (i/len(racks))%40 + 1
		_, err := st.CreateServer(ctx, store.UpsertServerInput{
			ZoneID:            zoneID,
			RackID:            &rack.ID,
			UPos:              &u,
			Hostname:          fmt.Sprintf("bench-node-%04d", idx),
			BMCIP:             ip,
			Username:          "admin",
			Password:          "bench-password",
			ProtocolMode:      model.ProtocolMock,
			IPMIDriver:        "LAN_2_0",
			IPMIPrivilege:     "administrator",
			Authcap:           true,
			EnabledCollectors: []string{"ipmi", "dcmi", "bmc", "chassis"},
			Tags:              map[string]string{"cluster": "bench"},
			Enabled:           true,
		})
		if err != nil {
			return nil, err
		}
	}
	return st.ListServers(ctx, nil, "")
}

func loginAPI(baseURL, user, pass string) (string, error) {
	body, _ := json.Marshal(map[string]string{"username": user, "password": pass})
	resp, err := http.Post(baseURL+"/api/v1/auth/login", "application/json", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(b))
	}
	var res struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return "", err
	}
	return res.Token, nil
}

func benchEndpoint(fullURL, token string, total, concurrency int) (p50, p95, p99, maxMs float64, errCnt int) {
	client := &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			MaxIdleConnsPerHost: concurrency * 2,
		},
	}
	jobs := make(chan struct{}, total)
	for i := 0; i < total; i++ {
		jobs <- struct{}{}
	}
	close(jobs)

	var (
		mu        sync.Mutex
		latencies = make([]float64, 0, total)
		errs      int
		wg        sync.WaitGroup
	)
	for w := 0; w < concurrency; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range jobs {
				start := time.Now()
				req, _ := http.NewRequest(http.MethodGet, fullURL, nil)
				req.Header.Set("Authorization", "Bearer "+token)
				resp, err := client.Do(req)
				if err != nil {
					mu.Lock()
					errs++
					mu.Unlock()
					continue
				}
				_, _ = io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				elapsed := float64(time.Since(start).Microseconds()) / 1000.0
				mu.Lock()
				if resp.StatusCode != http.StatusOK {
					errs++
				} else {
					latencies = append(latencies, elapsed)
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if len(latencies) == 0 {
		return 0, 0, 0, 0, errs
	}
	slices.Sort(latencies)
	pct := func(p float64) float64 {
		idx := int(float64(len(latencies)-1) * p)
		return latencies[idx]
	}
	return pct(0.50), pct(0.95), pct(0.99), latencies[len(latencies)-1], errs
}

var _ = uuid.Nil
