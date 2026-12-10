# bmc-monitor v2

> 企业级纯带外硬件监控与轻量 DCIM 平台（只读）—— **Go + NATS JetStream + PostgreSQL/TimescaleDB + React**  
> 彻底摆脱 Prometheus / Grafana / Alertmanager / ipmi_exporter，面向数百至上千台跨机房服务器设计。
>
> *如需轻量版（Prometheus + Grafana + Docker Compose 栈），请切换至 [`main`](../../tree/main) 分支（v1 稳定版）。*

---

## 核心特性（Phase 1–4 已全部实现）

- **Redfish + IPMI 双协议自动回退**：`auto` 模式优先走只读 **Redfish (HTTPS)**，不可达/不支持时自动回退至纯 Go 高并发 **`go-ipmi`**，老旧或特殊厂商（`authcap` / IPMI 1.5）兜底回退到 **`freeipmi`** CLI。
- **全链路消息队列解耦**：`bmc-collector` → **NATS JetStream**（`TELEMETRY` + `SEL` 双流）→ `bmc-ingester`（微批 `COPY` + `pgx.Batch` 流水线入库）→ **PostgreSQL + TimescaleDB**（Hypertable + `1m`/`1h` 连续聚合自动路由 + 自动压缩与保留策略）。
- **分布式 Zone 自动分片**：同一带外网段（Zone）部署多个 `bmc-collector` 时，基于 NATS KV 心跳与 Rendezvous 一致性哈希自动分片与故障转移。
- **自研告警引擎 (`bmc-alerter`)**：`Normal → Pending → Firing → Resolved` 状态机（重启持久化不丢状态）、预置 8 条核心硬件规则、支持按机房/Zone 覆写阈值、维护静默窗口（Silence）、**钉钉（官方 `timestamp\nsecret` 加签）/ 企业微信（UTF-8 字节安全截断）/ 飞书 / 通用 Webhook / SMTP** 一键测试投递，并通过 **SSE** 实时推送前端弹窗与角标。
- **企业级安全与 RBAC**：Argon2id 密码哈希 + HMAC-SHA256 HttpOnly 会话 Cookie + 三级角色（`admin` / `operator` / `viewer`）+ 可控过期与机房作用域的 **只读大屏分享链接（Share Token）** + 全量操作审计日志；BMC 凭据与通知密钥均经 **AES-256-GCM** 加密落库，Collector 凭据仅驻留内存零落盘。
- **SEL 硬件事件日志与 FRU 资产发现**：独立低频通道增量同步 SEL 日志，支持按级别检索；自动发现厂商/机型/序列号/BMC 固件/BIOS/CPU/内存/GPU 与扩展硬件明细。
- **自研 React + ECharts DCIM 面板**：机房总览（逐样本积分耗电/电费/碳排）、DCIM 机柜视图、单机硬件详情（监控曲线 + SEL 日志 + FRU 资产）、告警中心、服务器管理（实时探测 + CSV 批量导入）、采集器状态与安全权限后台。
- **v1 无缝迁移与千台压测验证**：内置 `bmc-migrate` 一键导入 v1 `ipmi.yml` + `bmc-targets.json` 并自动 AES-256-GCM 加密入库；实测 1,000 台规模下端到端写入 **542 host-batch/s（9,751 sensor-rows/s）**、Go 三核心进程总常驻内存仅 **65.7 MB RSS**（详见 [docs/benchmark.md](docs/benchmark.md)）。

详细架构设计与 Phase 1–4 路线图见 [docs/architecture.md](docs/architecture.md)，实测性能基准报告见 [docs/benchmark.md](docs/benchmark.md)。

---

## 快速体验（本地 All-in-One + 仿真 BMC）

只需要 Docker（跑 TimescaleDB 与 NATS）+ Go 1.24 + Node 22：

```bash
# 1. 启动 TimescaleDB 与 NATS JetStream
docker compose -f deploy/docker-compose.yml up -d timescaledb nats

# 2. 构建前端
cd web && npm install && npm run build && cd ..

# 3. 启动一体化服务并自动生成 6 台仿真 BMC（含正常、部分异常 .251、失联 .250）
SEED_MOCK_SERVERS=6 STATIC_DIR=web/dist go run ./cmd/bmc-allinone
```

打开浏览器访问 `http://localhost:8080`，约 15 秒即可看到实时曲线与设备清单。

---

## 从 v1 平滑迁移（`bmc-migrate`）

可直接读取 v1 分支（`main`）的 `ipmi.yml` 与 `bmc-targets.json`，解析各主机凭据、模块参数与标签，经 AES-256-GCM 加密后幂等导入 v2 PostgreSQL（重复运行自动跳过已存在 BMC IP）：

```bash
# 1. 预演检查解析结果（不写入数据库）
go run ./cmd/bmc-migrate \
  -ipmi /path/to/v1/ipmi.yml \
  -targets /path/to/v1/bmc-targets.json \
  -zone default-zone \
  -protocol auto \
  -dry-run

# 2. 正式加密导入（需与运行中的 bmc-api 使用相同的 DATABASE_URL 与 MASTER_KEY）
DATABASE_URL="postgres://bmc:bmcpass@localhost:5432/bmc_monitor?sslmode=disable" \
MASTER_KEY="your-production-master-key" \
go run ./cmd/bmc-migrate \
  -ipmi /path/to/v1/ipmi.yml \
  -targets /path/to/v1/bmc-targets.json \
  -zone default-zone \
  -protocol auto
```

---

## 千台规模压测（`bmc-bench`）

内置仿真压测工具可在本地验证千台服务器、25 个机柜的 NATS → Ingester → TimescaleDB 全链路吞吐与核心 API 延迟（P50/P95/P99）：

```bash
go run ./cmd/bmc-bench -servers 1000 -racks 25 -rounds 3 -requests 40 -concurrency 8 -api http://127.0.0.1:8080
```

完整实测数据见 [docs/benchmark.md](docs/benchmark.md)。

---

## 分布式生产部署（Docker Compose）

```bash
cp deploy/.env.example deploy/.env
# 编辑 deploy/.env，务必修改 POSTGRES_PASSWORD、MASTER_KEY 和 ADMIN_PASSWORD

docker compose -f deploy/docker-compose.yml --env-file deploy/.env up -d --build
```

跨隔离机房部署独立采集器时，只需在目标带外网段单独运行 `bmc-collector` 容器，指向中心 `NATS_URL`（或本地 NATS Leaf Node）与 `API_URL`，并配置对应 `COLLECTOR_ZONE` 和 `ZONE_TOKEN`。

---

## 测试与构建

```bash
# Go 静态检查与单元测试（含竞态检测）
go vet ./...
go test -v -race ./...

# 前端类型检查与构建
cd web && npm run build

# 编译全部二进制（含嵌入式前端、迁移与压测工具）
make build
```
