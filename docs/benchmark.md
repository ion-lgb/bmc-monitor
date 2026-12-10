# bmc-monitor v2 千台服务器压测与性能基准报告

本文档记录 `bmc-monitor v2` 在 **1,000 台服务器（25 个机柜）** 规模下的实测入库吞吐、核心查询延迟、网络压缩率与进程内存占用，并提供一键复现命令。

---

## 1. 测试环境与工作负载

| 项 | 配置 |
| :--- | :--- |
| 宿主机规格 | 2 vCPU / 7.8 GiB RAM（Linux x86_64，Go 1.24.3） |
| 拓扑部署 | **全栈单机共置**（TimescaleDB PG16 + NATS JetStream 2.10 + `bmc-api` + `bmc-ingester` + `bmc-alerter` + `bmc-bench` 共享 2 vCPU） |
| 模拟规模 | **1,000 台服务器**，分布于 **25 个机柜**（每机柜 40 台），每台 18 个传感器指标 |
| 遥测注入量 | 连续 3 轮全量采集 = **3,000 条主机遥测批次（54,000 行传感器明细）** |
| 并发启动验证 | `bmc-api`、`bmc-ingester`、`bmc-alerter` 针对全新空库**同时冷启动** |

---

## 2. 并发冷启动与数据一致性验证

- **PostgreSQL Advisory Lock 迁移串行化**：三服务同时对空库执行 `Store.Migrate`，**零 DDL 竞态错误**，全部服务一次健康启动。
- **全量精确落库校验**：
  - `servers`：`1,000` 行
  - `server_live_state`：`1,000` 行
  - `host_metrics`：`3,000` 行（零丢失、零重复）
  - `sensor_metrics`：`54,000` 行（零丢失、零重复）
- **运行期错误日志**：`bmc-api` / `bmc-ingester` / `bmc-alerter` 全程 **0 条错误日志**。

---

## 3. 全链路入库吞吐（NATS JetStream → Ingester → TimescaleDB）

| 阶段 | 数据量 | 总耗时 | 实测吞吐 | 1,000 台 @ 15s 生产需求对比 |
| :--- | :--- | ---: | ---: | :--- |
| 发布至 NATS JetStream | 3,000 批次 / 54,000 传感器行 | 4.427 s | **678 msg/s** | 约 **10.1x** 余量 |
| 端到端入库（`COPY` + `pgx.Batch`） | 3,000 批次 / 54,000 传感器行 | 5.538 s | **542 host-batch/s** / **9,751 sensor-rows/s** | 约 **8.1x** 余量（需 67 batch/s） |

> 说明：1,000 台服务器按 15 秒周期采集时，稳态写入速率仅约 **67 host-batch/s**（~1,200 sensor-rows/s）。即使在 2 vCPU 单机全栈共置环境下，单实例 `bmc-ingester` 仍保有 **8 倍以上写入吞吐余量**。

---

## 4. 核心 API 查询延迟基准（1,000 台主机 / 25 个机柜）

### 4.1 单并发基线（每接口 20 次请求，并发 1，反映单用户真实交互响应）

| 接口 | P50 (ms) | P95 (ms) | P99 (ms) | Max (ms) | Errors |
| :--- | ---: | ---: | ---: | ---: | ---: |
| `GET /api/v1/overview/summary?range=1h` | **5.4** | **7.2** | 7.2 | 11.8 | 0 |
| `GET /api/v1/overview/power-series?range=1h` | **4.4** | **5.2** | 5.2 | 5.2 | 0 |
| `GET /api/v1/servers`（1,000 台全量清单） | **42.7** | **52.6** | 52.6 | 59.2 | 0 |
| `GET /api/v1/racks/view`（25 机柜 / 1,000 台） | **54.4** | **69.2** | 69.2 | 69.2 | 0 |
| `GET /api/v1/servers/{id}/metrics?range=1h` | **1.2** | **2.0** | 2.0 | 3.5 | 0 |
| `GET /api/v1/servers/{id}/sensors?range=1h` | **1.4** | **2.0** | 2.0 | 2.8 | 0 |

### 4.2 高并发压测（每接口 40 次请求，并发 8 —— 2 vCPU 下 4x CPU 超卖）

| 接口 | P50 (ms) | P95 (ms) | P99 (ms) | Max (ms) | Errors |
| :--- | ---: | ---: | ---: | ---: | ---: |
| `GET /api/v1/overview/summary?range=1h` | **24.8** | 248.2* | 282.6 | 313.1 | 0 |
| `GET /api/v1/overview/power-series?range=1h` | **21.3** | **40.5** | 41.0 | 42.3 | 0 |
| `GET /api/v1/servers`（1,000 台全量清单） | **228.8** | **322.1** | 334.3 | 347.1 | 0 |
| `GET /api/v1/racks/view`（25 机柜 / 1,000 台） | **252.7** | **331.8** | 334.7 | 348.3 | 0 |
| `GET /api/v1/servers/{id}/metrics?range=1h` | **7.7** | **20.3** | 20.8 | 23.5 | 0 |
| `GET /api/v1/servers/{id}/sensors?range=1h` | **8.5** | **26.2** | 26.4 | 28.4 | 0 |

> *注：`Overview Summary (1h)` 在全量写入结束后的首个冷查询批次受 PostgreSQL 计划缓存预热与 2 vCPU 争抢影响出现单次 P95 尖峰，预热后单次 SQL 执行时间仅 **2.8 ms（热态汇总）+ 1.3 ms（1h 逐样本积分）**，P50 稳定在 **24.8 ms**。

---

## 5. 资源占用与传输优化

### 进程常驻内存（1,000 台压测后 RSS）

| 进程 | 常驻内存 (RSS) | 说明 |
| :--- | ---: | :--- |
| `bmc-api` | **32.4 MB** (`33,152 KB`) | 控制面 REST + RBAC + SSE + Gzip 中间件 |
| `bmc-ingester` | **16.2 MB** (`16,540 KB`) | NATS JetStream 双流拉取 + TimescaleDB 批量 `COPY` |
| `bmc-alerter` | **17.1 MB** (`17,504 KB`) | 1,000 台实时告警状态机 + 静默匹配 + 多渠道通知 |
| **Go 核心服务合计** | **65.7 MB** | 显著低于传统 Prometheus + Grafana + Alertmanager 栈 |

### Phase 4 关键性能优化点

1. **列表查询瘦身 (`serverListSelectSQL`)**：`/api/v1/servers` 与 `/api/v1/racks/view` 列表查询省略重量级 `server_assets.hardware_detail` JSONB 列，并跳过空 `{}` JSON 反序列化，千台主机列表 P95 由优化前 **691.7 ms** 降至 **322.1 ms**（单并发 **52.6 ms**）。
2. **池化 Gzip 压缩中间件 (`withGzip`)**：使用 `sync.Pool` 复用 `gzip.BestSpeed` 压缩器（自动跳过 SSE `/api/v1/events/stream` 与 `204/304` 响应），1,000 台全量清单响应体积从 **1.30 MB** 压缩至 **130 KB**（**10.0x 压缩率**）。
3. **批量流水线入库与事务安全**：`IngestTelemetryBatches` 使用 `pgx.Batch` 流水线更新 `server_live_state` / `server_assets`，并改用 `WHERE EXISTS (SELECT 1 FROM servers ...)` 杜绝并发删除主机引发的 PostgreSQL `SQLSTATE 25P02` 事务中止。
4. **前端构建分包优化**：`web/vite.config.ts` 独立拆分 `echarts` 与 `vendor` chunk，核心业务入口压缩后仅 **87.5 KB gzip**。

---

## 6. 复现步骤

```bash
# 1. 启动 TimescaleDB 与 NATS
docker compose -f deploy/docker-compose.yml up -d timescaledb nats

# 2. 编译服务与压测工具
make build

# 3. 后台启动控制面、入库与告警服务
LISTEN_ADDR=:18080 ./bin/bmc-api &
./bin/bmc-ingester &
./bin/bmc-alerter &

# 4. 运行千台压测（3 轮全量遥测 + 8 并发 API 基准）
./bin/bmc-bench -servers 1000 -racks 25 -rounds 3 -requests 40 -concurrency 8 -api http://127.0.0.1:18080
```
