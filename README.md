# bmc-monitor v2

> 企业级纯带外硬件监控与轻量 DCIM 平台（只读）—— **Go + NATS JetStream + PostgreSQL/TimescaleDB + React**  
> 彻底摆脱 Prometheus / Grafana / Alertmanager / ipmi_exporter，面向数百至上千台跨机房服务器设计。
>
> *如需轻量版（Prometheus + Grafana + Docker Compose 栈），请切换至 [`main`](../../tree/main) 分支（v1 稳定版）。*

---

## 核心特性（Phase 1 已实现）

- **全链路消息队列解耦**：`bmc-collector` → **NATS JetStream** → `bmc-ingester`（微批 `COPY` 入库）→ **PostgreSQL + TimescaleDB**（Hypertable + 连续聚合降采样 + 自动压缩与保留策略）。
- **分布式 Zone 自动分片**：同一带外网段（Zone）部署多个 `bmc-collector` 时，基于 NATS KV 心跳与 Rendezvous 一致性哈希自动分片与故障转移。
- **纯内存零落盘凭据**：BMC 密码在库内以 **AES-256-GCM** 加密保存；Collector 凭 Zone Token 拉取目标后仅驻留内存，绝不写宿主机文件。
- **保存前实时探测（NATS RPC）**：网页点击「先实时探测」，控制面经 NATS Request-Reply 路由到目标 Zone 的在线 Collector 实测连通性与硬件信息。
- **内置硬件领域规范化**：保留 v1 全部实战经验——自动过滤 `CPU_TJMAX` / `*Limit*` 参考阈值、进风温度取前部探头最小值、逐样本积分精准计算 kWh 与电费/碳排、严格区分「在线 / 部分异常 / 失联 / 未知」。
- **自研 React + ECharts DCIM 面板**：机房总览、能耗与进风趋势、可搜索下钻清单、单机硬件详情（铭牌 + 温度/功耗曲线 + 传感器明细）、服务器管理与在线采集器健康监控。

详细架构设计与 Phase 1–4 路线图见 [docs/architecture.md](docs/architecture.md)。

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

## 分布式生产部署（Docker Compose）

```bash
cp deploy/.env.example deploy/.env
# 编辑 deploy/.env，务必修改 POSTGRES_PASSWORD 和 MASTER_KEY

docker compose -f deploy/docker-compose.yml --env-file deploy/.env up -d --build
```

跨隔离机房部署独立采集器时，只需在目标带外网段单独运行 `bmc-collector` 容器，指向中心 `NATS_URL`（或本地 NATS Leaf Node）与 `API_URL`，并配置对应 `COLLECTOR_ZONE` 和 `ZONE_TOKEN`。

---

## 测试与构建

```bash
# Go 单元测试（含竞态检测）
go test -v -race ./...

# 前端类型检查与构建
cd web && npm run build

# 编译全部二进制（含嵌入式前端）
make build
```
