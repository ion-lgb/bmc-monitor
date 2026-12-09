# bmc-monitor v2 架构与详细设计文档

> **定位**：面向数百至上千台服务器的企业级纯带外硬件监控与轻量 DCIM 平台（只读）  
> **目标**：彻底脱离 Prometheus / Grafana / Alertmanager / ipmi_exporter，以 **Go + NATS JetStream + PostgreSQL/TimescaleDB + React** 构建统一、高并发、可跨机房水平扩展的自研系统  
> **演进策略**：在现有仓库新建 `v2` 分支开发，`main` 分支保留为 `v1` 稳定版

---

## 1. 设计目标与边界

### 1.1 核心范围（已确认）
- **管理规模**：数百至数千台服务器，支持多机房（Site）、多隔离带外管理网段（Zone）的分布式采集。
- **功能边界（严格只读）**：
  - 硬件实时与历史遥测（温度、风扇、电源/整机功耗、输入/板载电压、健康状态、采集健康度）。
  - 机房级能耗与热力分析（总功耗、逐样本积分耗电量、电费、碳排放、进风温度、ΔT、PSU 效率）。
  - 轻量资产与 DCIM（机房 → 机柜 → U 位层级；自动采集 FRU 机型/厂商/序列号/BMC 固件/BIOS/硬件规格）。
  - SEL（System Event Log）硬件事件日志持续拉取与检索。
  - 可配置告警引擎（阈值规则、按机房/标签覆写、维护静默、多渠道通知）。
  - **明确不做**：远程开关机/重启、BIOS 修改、清空 SEL、KVM 控制台等任何对 BMC 产生副作用的写操作。
- **采集对象**：纯带外硬件（**Redfish 优先 + IPMI 兜底**），不包含 ESXi 虚拟化层监控。

### 1.2 从 v1 继承的关键领域经验
[v1 README](file:///home/antigravity/ion-lgb/bmc-monitor/README.md) 中踩过的硬件坑将作为一等公民内置到 v2 的领域规范化层（Normalizer），不再依赖难维护的 PromQL / Grafana 正则技巧：
1. **BMC 并发 Session 保护**：每台 BMC 严格串行采集（per-target mutex / token），默认跳过高频重查询（如每次 15s 全量拉 SEL，改为独立低频通道如每 5 分钟增量拉取）。
2. **异常传感器与常量过滤**：规范化层按统一规则标记并排除 `CPU_TJMAX`、`TControl`、`*Limit*`、`*Max*`、`*Min*` 等参考阈值常量，避免误触发高温告警。
3. **精准耗电量积分**：禁止 `avg(power) * window`，在 TimescaleDB 内按真实采集样本间隔（`sample_interval_sec`）或分段积分计算 kWh，避免新加/下线主机导致的数倍高估。
4. **“失联”与“未知”严格区分**：采集器无论成功失败均上报 `scrape_status` 心跳事件，区分 `up` / `partial` / `down` / `unknown` 四态，同时识别“BMC 在线但主机已关机（chassis power off）”状态。
5. **进风温度聚合口径**：单机进风温度取前部 inlet 传感器最小值，排除主板内部 `MB_Inlet` / `SW_Inlet` 偏高探头。

---

## 2. 系统总体架构

### 2.1 分布式拓扑

```mermaid
flowchart LR
    subgraph ZoneA["隔离带外网段 Zone A (IDC-1)"]
        BMC1["BMC 集群 (IPMI / Redfish)"]
        ColA["bmc-collector (Go + freeipmi)"]
        LeafA["NATS Leaf Node (可选)"]
        BMC1 <-->|"UDP 623 / HTTPS 443"| ColA
        ColA -->|"mTLS / Token"| LeafA
    end

    subgraph ZoneB["隔离带外网段 Zone B (IDC-2)"]
        BMC2["BMC 集群 (IPMI / Redfish)"]
        ColB["bmc-collector (Go + freeipmi)"]
        BMC2 <-->|"UDP 623 / HTTPS 443"| ColB
    end

    subgraph Core["中心控制与数据平面"]
        NATS["NATS JetStream Cluster"]
        Ingest["bmc-ingester (批量消费入库)"]
        Alert["bmc-alerter (告警状态机 + 通知)"]
        API["bmc-api (控制面 REST/WS + 静态前端)"]
        DB["PostgreSQL + TimescaleDB"]
    end

    subgraph Users["用户与外部渠道"]
        Web["React DCIM 前端"]
        Notify["钉钉 / 企微 / 飞书 / Webhook / SMTP"]
    end

    LeafA -->|"单一出站加密连接"| NATS
    ColB -->|"单一出站加密连接"| NATS
    NATS -->|"JetStream Pull Consumer"| Ingest
    NATS -->|"JetStream Pull Consumer"| Alert
    Ingest -->|"COPY / Batch Insert"| DB
    Alert -->|"规则/静默/事件读写"| DB
    Alert --> Notify
    API <--> DB
    API <-->|"配置推送 & 即时探测 RPC"| NATS
    Web <-->|"HTTPS / WebSocket"| API
```

### 2.2 核心服务职责（Monorepo，单 Go Module）

支持两种部署形态：
- **企业分布式部署**：各组件独立容器/副本水平扩展（`bmc-api`、`bmc-ingester`、`bmc-alerter`、`bmc-collector`）。
- **开发/小规模 All-in-One 模式**：通过 `bmc-server --all-in-one` 同一进程启动 API + Ingester + Alerter + 内置本地 Collector，方便本地联调与中小型试用。

| 组件 | 语言 | 职责 | 水平扩展方式 |
|---|---|---|---|
| `bmc-collector` | Go (+ `freeipmi`) | 按 Zone 注册、内存缓存目标凭据、并发调度 Redfish/IPMI 采集、传感器规范化、响应“保存即测” RPC | 同 Zone 多副本按 `server_id` 一致性哈希分片 |
| `bmc-ingester` | Go | 消费 JetStream 遥测/资产/SEL 流，微批聚合并通过 `pgx.CopyFrom` 高效写入 TimescaleDB | JetStream Durable Pull Consumer 多副本竞争消费 |
| `bmc-alerter` | Go | 消费实时遥测与抓取状态流，维护告警状态机、静默匹配、防抖/聚合/重发与多渠道投递 | 按 `server_id` 分区或主备 Lease 选主（基于 NATS KV） |
| `bmc-api` | Go | 资产/机房/服务器 CRUD、凭据加密、时序查询 API、WebSocket 实时状态推送、RBAC 鉴权、托管前端静态资源 | 无状态多副本 |
| `web` | React + TS + Vite | DCIM 机房总览、机柜视图、单机硬件详情、SEL 检索、告警中心、采集器状态监控与规则管理 | 构建产物可由 Nginx 或 `bmc-api` 托管 |

### 2.3 容量估算（以 1,000 台服务器为基准）
- **采集吞吐**：1,000 台 × 每台平均 ~60 个数值传感器 ÷ 15s = **~4,000 数据点/秒**（若按主机打包为 1 条 NATS 消息，仅 **~67 条消息/秒**，每条 ~4KB ≈ 270 KB/s，NATS 单节点余量超过 100 倍）。
- **数据库写入**：`bmc-ingester` 每 1 秒或每 5,000 行执行一次 PostgreSQL `COPY`，1,000 台服务器在 4C8G TimescaleDB 上 CPU 占用通常低于 15%。
- **磁盘空间**：开启 TimescaleDB 列式压缩（压缩比约 90%+）后：
  - 原始 15s 传感器数据保留 **7~14 天**：约 8~15 GB
  - `1m` 连续聚合保留 **30 天**：约 3~5 GB
  - `1h` 连续聚合保留 **365 天**：约 1~2 GB

---

## 3. 消息总线设计（NATS JetStream）

选用 NATS JetStream 同时承担 **持久化数据流**、**实时 RPC 探测** 和 **配置同步通知**，无需引入额外的 Redis 或服务发现组件。

### 3.1 JetStream Streams 与 Subject 规范

| Stream | Subject 模式 | 保留策略 | 消费者 | 用途 |
|---|---|---|---|---|
| `TELEMETRY` | `bmc.telemetry.<zone>.<server_id>` | `LimitsPolicy`（保留 6h 或 4GB，防 DB 短暂维护丢数据） | `ingester-telemetry`、`alerter-eval` | 15s 级传感器快照、整机功耗、电源状态、抓取结果 |
| `ASSETS` | `bmc.assets.<zone>.<server_id>` | `LimitsPolicy`（保留 24h） | `ingester-assets` | 低频（默认 1h 或变更时）FRU 硬件清单、固件版本、网卡/硬盘/内存槽位信息 |
| `SEL` | `bmc.sel.<zone>.<server_id>` | `LimitsPolicy`（保留 24h） | `ingester-sel`、`alerter-sel` | 低频（默认 5m）增量 SEL 硬件事件日志 |
| `CONTROL` | `bmc.collector.heartbeat.<zone>.<collector_id>` | Core NATS + NATS KV (`collector_registry`) | `bmc-api` | Collector 心跳、版本、负载、分片成员感知 |
| `RPC` | `bmc.cmd.<zone>.probe` | Core NATS Request-Reply（Queue Group `<zone>`） | `bmc-collector` | 替代 v1 的同步直连测试：用户在网页点击“保存并测试”，API 经 NATS 路由到目标 Zone 的 Collector 实测并返回明细 |

### 3.2 核心消息契约（TelemetryBatch，JSON/Protobuf）

> Phase 1 先使用强 Schema JSON（可平滑升级为 Protobuf），便于排错和抓包。

```json
{
  "schema_version": 1,
  "collected_at": "2026-12-09T15:30:00Z",
  "collector_id": "col-idc1-01",
  "zone": "idc1-oob",
  "server_id": "srv_01J...",
  "bmc_ip": "10.20.1.15",
  "protocol_used": "redfish",
  "scrape": {
    "status": "up",
    "duration_ms": 640,
    "power_state": "on",
    "collectors": {
      "sensors": "ok",
      "power": "ok",
      "chassis": "ok"
    },
    "error": ""
  },
  "summary": {
    "total_power_watts": 412.5,
    "inlet_temp_c": 23.0,
    "max_cpu_temp_c": 64.0,
    "max_gpu_temp_c": 58.0,
    "cpu_count": 2,
    "gpu_count": 4,
    "abnormal_sensor_count": 0
  },
  "sensors": [
    {
      "key": "temp:CPU1_Temp",
      "name": "CPU1 Temp",
      "category": "temperature",
      "subsystem": "cpu",
      "value": 64.0,
      "unit": "C",
      "state": "ok",
      "is_threshold_ref": false
    }
  ]
}
```

> **设计亮点**：`summary` 字段由 Collector 规范化层直接计算好随包下发，前端总览页和告警引擎无需每次从几十条原始传感器里临时做复杂正则聚合，查询延迟可稳定在 50ms 以内。

---

## 4. 采集器设计（Redfish + go-ipmi + freeipmi）

### 4.1 协议优先级与回退策略

```mermaid
flowchart TD
    Start["调度周期触发 (默认 15s)"] --> Lock{"获取单机并发锁"}
    Lock -->|"上一轮未结束"| Skip["记录 scrape_overlap 指标并跳过"]
    Lock -->|"获取成功"| Mode{"主机 protocol_mode"}

    Mode -->|"auto / redfish"| RF["Redfish 采集 (HTTPS / gofish)"]
    RF -->|"成功"| Norm["统一传感器规范化层 (Normalizer)"]
    RF -->|"不支持或鉴权/连接失败"| Fallback{"允许回退 IPMI?"}
    Fallback -->|"是"| IPMI
    Fallback -->|"否"| Fail["上报 down + 诊断建议"]

    Mode -->|"ipmi_go"| IPMI["纯 Go IPMI (go-ipmi)"]
    IPMI -->|"成功"| Norm
    IPMI -->|"特定厂商协议异常"| FreeFallback{"允许回退 freeipmi?"}
    FreeFallback -->|"是"| FreeIPMI["freeipmi CLI 驱动 (支持 authcap / LAN 1.5)"]
    FreeFallback -->|"否"| Fail

    Mode -->|"ipmi_freeipmi"| FreeIPMI
    FreeIPMI -->|"成功"| Norm
    FreeIPMI -->|"失败"| Fail

    Norm --> Pub["发布到 NATS JetStream (TELEMETRY)"]
```

### 4.2 采集器关键机制
1. **三类独立调度频率**（避免打满 BMC Session 槽位）：
   - **高频遥测**（默认 `15s`，支持按机房/主机调整）：温度、风扇、电压、功率、健康状态、电源状态。
   - **中频事件**（默认 `5m`）：增量拉取 SEL（记录每台机器最后同步的 `record_id` / `timestamp`），避免重复入库。
   - **低频资产**（默认 `1h` + 首次上线立即执行）：FRU 厂商/型号/序列号、BMC 固件、BIOS 版本、Redfish 内存容量/磁盘/RAID/网卡清单。
2. **故障退避（Circuit Breaker / Backoff）**：
   - 连续失联超过 N 次的 BMC，采集间隔自动指数退避（例如 `15s -> 30s -> 60s -> 120s`），避免上百台断电/拔网线的机器把 Collector 协程池和超时队列拖垮；一旦恢复立即切回正常频率。
3. **跨副本自动分片（Rendezvous / Consistent Hashing）**：
   - 同一 `zone` 下部署多个 `bmc-collector` 时，各副本通过 NATS KV 租约（TTL 15s）注册存活状态；每个副本对本 Zone 的服务器列表按 `server_id` 做一致性哈希，只负责归属自己的子集。某副本宕机后 15s 内其余副本自动接管，无需人工分配。
4. **“保存并测试”实时诊断**：
   - 保留 v1 广受好评的即时反馈体验：前端提交新增/修改表单时，可先调 `POST /api/v1/servers/probe`，由 `bmc-api` 经 NATS Request-Reply 转发给目标 `zone` 的 Collector 立即探测，返回可用协议（Redfish / IPMI）、采集器健康列表、厂商型号预览及失败排查建议。

---

## 5. 数据模型与 TimescaleDB 存储设计

### 5.1 关系型元数据表（PostgreSQL）

| 表名 | 核心字段 | 说明 |
|---|---|---|
| `sites` | `id`, `name`, `region`, `electricity_price_kwh`, `carbon_factor_kg_kwh` | 机房维度，支持不同机房配置各自电价与碳排系数 |
| `racks` | `id`, `site_id`, `name`, `total_u`, `power_budget_watts` | 机柜维度，支持机柜级功耗预算与温度分布 |
| `zones` | `id`, `site_id`, `name`, `token_hash`, `scrape_interval_sec` | 采集隔离网段，关联 `bmc-collector` 身份凭证 |
| `servers` | `id`, `zone_id`, `rack_id`, `u_pos`, `hostname`, `bmc_ip`, `protocol_mode`, `ipmi_driver`, `ipmi_privilege`, `authcap`, `enabled_collectors`, `tags (jsonb)`, `enabled` | 服务器主表，`tags` 支持按业务/集群打标 |
| `server_credentials` | `server_id`, `username`, `password_ciphertext`, `key_version`, `updated_at` | 与 `servers` 分表存储，密文为 **AES-256-GCM**，主密钥由环境变量/KMS 注入，支持密钥版本轮换 |
| `server_assets` | `server_id`, `vendor`, `model`, `serial_number`, `bmc_firmware`, `bios_version`, `cpu_model`, `cpu_count`, `memory_total_gb`, `gpu_count`, `hardware_detail (jsonb)`, `updated_at` | FRU / Redfish 自动发现的静态硬件资产 |
| `server_live_state` | `server_id`, `status`, `power_state`, `protocol_used`, `last_seen_at`, `total_power_watts`, `inlet_temp_c`, `max_cpu_temp_c`, `max_gpu_temp_c`, `abnormal_sensor_count`, `last_error` | **热态快照表**（每次消费 UPSERT），让千台设备总览列表查询毫秒级返回，无需扫描时序大表 |
| `sel_events` | `id`, `server_id`, `record_id`, `occurred_at`, `severity`, `sensor_type`, `message`, `raw_json` | 按 `(server_id, record_id, occurred_at)` 幂等去重，按时间分区 |
| `alert_rules` | `id`, `name`, `metric_type`, `condition_expr`, `threshold`, `for_duration_sec`, `severity`, `scope_filter (jsonb)`, `channel_ids`, `enabled` | 告警规则，支持 `scope_filter` 按 `site_id` / `tags` / `server_id` 覆写 |
| `alert_silences` | `id`, `matchers (jsonb)`, `starts_at`, `ends_at`, `comment`, `created_by` | 维护窗口静默规则 |
| `alert_events` | `id`, `fingerprint`, `rule_id`, `server_id`, `status (firing/resolved)`, `started_at`, `resolved_at`, `last_notified_at`, `value`, `summary` | 告警生命周期与历史记录 |
| `notification_channels` | `id`, `name`, `type (dingtalk/wecom/feishu/webhook/smtp)`, `config_ciphertext`, `enabled` | 通知渠道配置（密钥/Webhook 同样加密落库） |
| `users` / `share_tokens` / `audit_logs` | 标准 RBAC 与只读分享令牌表 | 支持 `admin` / `operator` / `viewer`、带过期时间与作用域的只读大屏 Token、全量操作审计 |

### 5.2 时序 Hypertables（TimescaleDB）

```sql
-- 1. 主机级高频摘要指标（每台每 15s 1 行，千台仅 ~67 行/秒）
CREATE TABLE host_metrics (
    time                  TIMESTAMPTZ NOT NULL,
    server_id             UUID        NOT NULL,
    scrape_status         SMALLINT    NOT NULL, -- 0=down, 1=partial, 2=up
    power_state           SMALLINT    NOT NULL, -- 0=off, 1=on, 2=unknown
    scrape_duration_ms    INT,
    sample_interval_sec   SMALLINT    NOT NULL, -- 用于精准逐样本 kWh 积分
    total_power_watts     REAL,
    inlet_temp_c          REAL,
    outlet_temp_c         REAL,
    max_cpu_temp_c        REAL,
    max_gpu_temp_c        REAL,
    psu_efficiency_pct    REAL,
    abnormal_sensor_count SMALLINT
);
SELECT create_hypertable('host_metrics', 'time', chunk_time_interval => INTERVAL '1 day');
CREATE INDEX idx_host_metrics_server_time ON host_metrics (server_id, time DESC);

-- 2. 传感器明细指标（按单机详情页按需钻取）
CREATE TABLE sensor_metrics (
    time             TIMESTAMPTZ NOT NULL,
    server_id        UUID        NOT NULL,
    sensor_key       TEXT        NOT NULL, -- 如 "temp:CPU1_Temp"
    category         SMALLINT    NOT NULL, -- temp/fan/voltage/power/discrete
    value            REAL,
    state            SMALLINT    NOT NULL  -- 0=ok, 1=warning, 2=critical, 3=na
);
SELECT create_hypertable('sensor_metrics', 'time', chunk_time_interval => INTERVAL '1 day');
CREATE INDEX idx_sensor_metrics_server_key_time ON sensor_metrics (server_id, sensor_key, time DESC);
```

### 5.3 自动降采样、压缩与保留策略
- **Continuous Aggregates（TimescaleDB 连续聚合）**：
  - `host_metrics_1m`（1 分钟粒度：avg/max/min 温度、avg 功耗、累计 `energy_wh = SUM(total_power_watts * sample_interval_sec) / 3600.0`）
  - `host_metrics_1h`（1 小时粒度：用于 30 天~1 年能耗报表与电费统计）
  - `sensor_metrics_5m`（5 分钟粒度：用于单机长周期传感器趋势）
- **自动压缩与 TTL**：
  - `host_metrics` / `sensor_metrics` 原始数据：超过 2 天自动列式压缩，保留 **14 天**（可配置）。
  - `1m` / `5m` 聚合视图保留 **60 天**；`1h` 聚合视图保留 **365 天**。
- **查询自动路由**：API 层根据请求时间跨度自动选表（`<= 6h` 查原始表、`6h~7d` 查 `1m/5m` 视图、`> 7d` 查 `1h` 视图），保证无论查 1 小时还是 1 年都保持毫秒~百毫秒级响应。

---

## 6. 告警引擎设计（bmc-alerter）

### 6.1 状态机与防抖

```mermaid
stateDiagram-v2
    [*] --> Normal
    Normal --> Pending : 条件满足
    Pending --> Normal : 未满 for_duration 即恢复
    Pending --> Firing : 持续满足 >= for_duration
    Firing --> Firing : 超过 repeat_interval 且未静默 -> 重复通知
    Firing --> Resolved : 条件恢复 -> 发送恢复通知
    Resolved --> Normal : 归档状态
```

### 6.2 关键特性与 v1 缺陷根治
1. **状态持久化**：活跃告警状态写入 PostgreSQL `alert_events`（同时缓存于内存），`bmc-alerter` 重启不丢 `pending`/`firing` 状态、不重复轰炸。
2. **默认预置规则模板**（首次初始化自动灌入，用户可界面编辑/按机房覆写）：
   - `BMCUnreachable`（失联 2m，critical）
   - `BMCPartialFailure`（部分采集失败 5m，warning）
   - `CpuTemperatureHigh`（> 90°C 持续 5m，warning）
   - `GpuTemperatureHigh`（> 90°C 持续 5m，warning）
   - `FanSensorCritical` / `PsuSensorCritical` / `MemorySensorCritical`（异常持续 3m，critical）
   - `CollectorOffline`（某 Zone 采集器心跳超时 1m，critical——取代 v1 的 `AlertWebhookDown`）
3. **通知渠道实现规范**（直接规避 v1 中发现的问题）：
   - **钉钉**：严格按官方规范使用 `HMAC-SHA256(secret, "{timestamp}\n{secret}")`，URL 参数仅带 `timestamp` 和 `sign`。
   - **企业微信**：按 **UTF-8 字节长度**（而非字符数）截断至 4096 字节以内，确保中文多告警合并不断裂。
   - **飞书 / 通用 Webhook / SMTP**：统一实现 `Notifier` 接口，带指数退避重试与投递日志记录（页面可直接查看发送成功/失败记录并一键发送测试消息）。

---

## 7. 安全模型与认证授权

| 维度 | 设计方案 |
|---|---|
| **角色权限 (RBAC)** | `admin`（全部权限：用户/渠道/系统设置/Zone Token）、`operator`（服务器与机柜 CRUD、规则与静默管理、触发探测）、`viewer`（纯只读查看所有看板、SEL、告警历史，不可看凭据） |
| **匿名大屏 / 分享模式** | 默认关闭全站匿名；管理员可创建带过期时间、可随时吊销、限定机房范围的 **Share Token 链接**（`/share/<token>`），替代 v1 风险较高的全局匿名开放 |
| **外部认证预留** | 认证层抽象 `Authenticator` 接口，Phase 1 实现本地账号（Argon2id 密码哈希 + HttpOnly/SameSite Cookie + CSRF 防护），后续无缝接入 OIDC / LDAP |
| **BMC 凭据保护** | 1) 静态：数据库内以 `AES-256-GCM` 加密，主密钥 `MASTER_KEY` 仅从环境变量或 KMS 读取，不落配置文件；<br>2) 传输：`bmc-collector` 携带 Zone Token 经 HTTPS/TLS 从 `bmc-api` 拉取所属 Zone 的目标清单；<br>3) 运行时：凭据**只存 Collector 进程内存**，绝不写本地磁盘，避免宿主机文件泄露 |
| **反代友好** | 前后端走同一端口（`bmc-api` 托管 SPA），不再需要复杂域名重定向校验，反代配置简化为标准单条 `proxy_pass` |

---

## 8. API 契约与前端信息架构

### 8.1 核心 REST + WebSocket API（`/api/v1`）
- **认证与用户**：`/auth/login`, `/auth/logout`, `/auth/me`, `/users`, `/share-tokens`
- **拓扑与资产**：`/sites`, `/racks`, `/zones`, `/collectors`（查看在线采集器与分片负载）
- **服务器管理**：`/servers`（支持批量 CSV/JSON 导入）, `/servers/probe`（经 NATS 实时探测）, `/servers/:id/assets`, `/servers/:id/sel`
- **监控与能耗查询**：
  - `GET /overview/summary`（机房级总功耗、能耗、电费、碳排、在线统计、进风温差）
  - `GET /overview/power-series`（各机房/服务器功耗趋势）
  - `GET /servers/:id/metrics`（支持 `from/to` 自动切换原始/降采样表）
  - `WS /ws/live`（推送服务器状态变更、新告警触发/恢复，告别页面手动刷新）
- **告警中心**：`/alert-rules`, `/alert-silences`, `/alert-events`, `/notification-channels`, `/notification-channels/:id/test`

### 8.2 React 前端页面规划
1. **机房总览（Fleet Overview）**：顶部 KPI 卡片（服务器总数/开机/失联/实时总功耗/逐样本耗电量/电费/碳排/进风温度与 ΔT/异常传感器）+ 功耗趋势 ECharts + 可筛选下钻的服务器实时清单（支持按机房/机柜/状态/关键字搜索）。
2. **机柜视图（Rack View）**：按机房切换机柜，可视化展示各 U 位设备状态、温度热力与机柜功耗预算占比。
3. **单机详情（Server Detail）**：顶部硬件铭牌（厂商/机型/序列号/BMC 固件/CPU·GPU·内存概览/协议类型）+ 温度/GPU/风扇/功耗/电压时序图 + 离散传感器状态表 + **SEL 硬件事件日志 Tab**。
4. **告警中心（Alerts）**：当前活跃告警、历史告警时间线、规则配置（含机房级覆写）、维护静默窗口、通知渠道测试。
5. **资产与系统管理（Inventory & Admin）**：服务器增删改与批量导入（保存即测）、机房/机柜管理、Zone 与分布式 Collector 健康面板、用户权限与只读分享链接管理。

---

## 9. Monorepo 目录规划（`v2` 分支）

```text
bmc-monitor/ (branch: v2)
├── cmd/
│   ├── bmc-api/            # 控制面 API + 静态前端托管
│   ├── bmc-collector/      # 分布式带外采集器
│   ├── bmc-ingester/       # NATS -> TimescaleDB 批量写入
│   ├── bmc-alerter/        # 告警状态机与通知投递
│   └── bmc-allinone/       # 开发/小规模单二进制整合入口
├── internal/
│   ├── collector/          # 调度器、一致性哈希分片、退避控制
│   │   ├── driver/         # redfish / goipmi / freeipmi / mock 驱动
│   │   └── normalizer/     # 传感器分类、CPU_TJMAX 过滤、summary 聚合
│   ├── ingest/             # JetStream 消费、COPY 批处理、热态 UPSERT
│   ├── alert/              # 状态机、静默匹配、钉钉/企微/飞书/SMTP 投递
│   ├── api/                # HTTP 路由、WebSocket Hub、RBAC/CSRF 中间件
│   ├── crypto/             # AES-256-GCM 凭据加解密与密钥版本管理
│   ├── store/              # PostgreSQL + TimescaleDB 仓储与 SQL migrations
│   └── bus/                # NATS JetStream 流定义、发布与 RPC 封装
├── web/                    # React + TypeScript + Vite + Tailwind + ECharts
├── deploy/
│   ├── docker-compose.yml  # 完整基础设施（TimescaleDB + NATS + 全服务）
│   ├── Dockerfile.api
│   ├── Dockerfile.collector # 内置 freeipmi 工具
│   └── ...
└── docs/
    └── architecture.md
```

---

## 10. 分阶段实施路线（Milestones）

| 阶段 | 核心交付物 | 验收标准 |
|---|---|---|
| **Phase 1：骨架与端到端数据链路** | 建 `v2` 分支；`deploy/docker-compose.yml`（TimescaleDB + NATS）；SQL migrations；`bmc-collector`（Mock + `freeipmi` 驱动）→ NATS → `bmc-ingester` → `bmc-api`（服务器 CRUD + 加密存储 + 即时探测 RPC）+ 基础 React 总览与单机页 | 本地一条命令拉起全栈；Mock 100 台 BMC 持续采集入库；网页增删机器并即时看到功耗/温度曲线 |
| **Phase 2：双协议采集与 DCIM 资产化** | 补齐 Redfish (`gofish`) 优先 + `go-ipmi` 主采 + `freeipmi` 回退；FRU 自动发现；SEL 增量采集与检索；TimescaleDB 连续聚合与逐样本 kWh 耗电统计；机房/机柜/Zone 分片管理与多 Collector 故障转移 | 真实 BMC（Redfish + IPMI）实测通过；同 Zone 双 Collector 杀掉一个 15s 内自动接管；电费/耗电计算与实测误差 < 2% |
| **Phase 3：企业级告警与安全闭环** | `bmc-alerter` 完整状态机 + 预置规则 + 静默窗口 + 钉钉/企微/飞书/Webhook/SMTP；本地用户 RBAC + Share Token 只读大屏 + 审计日志；WebSocket 实时推送 | 断网/高温/传感器异常端到端触发与恢复通知；钉钉加签与企微超长中文测试全通过；未登录不可访问管理接口 |
| **Phase 4：压测、迁移与生产化** | 1,000 台 Mock BMC 稳定性压测（内存/CPU/写入延迟报告）；提供从 v1 `ipmi.yml` + `bmc-targets.json` 一键导入 v2 的迁移脚本；完善 CI（Go test + Race detector + Frontend build + Compose 校验） | 1,000 台 15s 采集连续运行 24h 无内存泄漏、API P95 < 150ms、全套 CI 绿灯 |

---

## 审阅确认点

请在审阅后确认以下 3 点（如有调整可直接指出）：
1. **部署形态**：是否认可同时提供“分布式多服务 Compose”与“本地开发 All-in-One 入口”？
2. **Phase 1 驱动顺序**：Phase 1 先用 `Mock + freeipmi` 快速跑通端到端链路（确保第一周就能连真实 BMC 看到完整界面），Phase 2 再接入 `Redfish + go-ipmi` 主驱动并做自动回退——这个顺序是否符合你的预期？
3. **v1 顺手修复**：在切 `v2` 分支前，是否需要顺手把 `main` 分支上 v1 的硬编码域名和钉钉加签等小 Bug 先修掉？
