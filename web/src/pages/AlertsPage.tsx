import { useEffect, useState } from "react";
import { Bell, BellOff, Plus, RefreshCw, Send, ShieldAlert, Trash2 } from "lucide-react";
import { api } from "../api";
import type { AlertEvent, AlertRule, AlertSilence, AuthMe, NotificationChannel } from "../types";

interface Props {
  me: AuthMe;
  siteId: string;
  onSelectServer: (id: string) => void;
}

type AlertTab = "events" | "rules" | "silences" | "channels";

const METRIC_OPTIONS = [
  { value: "bmc_unreachable", label: "BMC 失联 (status == down)" },
  { value: "bmc_partial_failure", label: "BMC 部分异常 (status == partial)" },
  { value: "cpu_temp_high", label: "CPU 温度过高 (> 阈值 °C)" },
  { value: "gpu_temp_high", label: "GPU 温度过高 (> 阈值 °C)" },
  { value: "inlet_temp_high", label: "进风温度过高 (> 阈值 °C)" },
  { value: "fan_sensor_critical", label: "风扇传感器异常" },
  { value: "psu_sensor_critical", label: "电源传感器异常" },
  { value: "memory_sensor_critical", label: "内存传感器异常" },
  { value: "abnormal_sensor_count", label: "异常传感器总数 (>= 阈值)" },
  { value: "collector_offline", label: "Zone 采集器离线" },
];

export function AlertsPage({ me, siteId, onSelectServer }: Props) {
  const isAdmin = me.role === "admin" && !me.is_share;
  const isOperator = (me.role === "admin" || me.role === "operator") && !me.is_share;
  const isShare = Boolean(me.is_share);

  const [tab, setTab] = useState<AlertTab>("events");
  const [statusFilter, setStatusFilter] = useState("all");
  const [events, setEvents] = useState<AlertEvent[]>([]);
  const [rules, setRules] = useState<AlertRule[]>([]);
  const [silences, setSilences] = useState<AlertSilence[]>([]);
  const [channels, setChannels] = useState<NotificationChannel[]>([]);
  const [msg, setMsg] = useState<{ type: "ok" | "err"; text: string } | null>(null);

  // 新建规则表单
  const [ruleName, setRuleName] = useState("");
  const [metricType, setMetricType] = useState("cpu_temp_high");
  const [threshold, setThreshold] = useState(85);
  const [forSec, setForSec] = useState(180);
  const [severity, setSeverity] = useState<"warning" | "critical">("warning");
  const [scopeZone, setScopeZone] = useState("");

  // 新建静默表单
  const [silenceIP, setSilenceIP] = useState("");
  const [silenceRule, setSilenceRule] = useState("");
  const [silenceDuration, setSilenceDuration] = useState(60);
  const [silenceComment, setSilenceComment] = useState("");

  // 新建通知渠道表单
  const [chName, setChName] = useState("");
  const [chType, setChType] = useState<"dingtalk" | "wecom" | "feishu" | "webhook" | "smtp">("dingtalk");
  const [chWebhook, setChWebhook] = useState("");
  const [chSecret, setChSecret] = useState("");
  const [smtpHost, setSmtpHost] = useState("");
  const [smtpPort, setSmtpPort] = useState("587");
  const [smtpFrom, setSmtpFrom] = useState("");
  const [smtpTo, setSmtpTo] = useState("");
  const [smtpUser, setSmtpUser] = useState("");
  const [smtpPass, setSmtpPass] = useState("");

  const load = async () => {
    try {
      const ev = await api.listAlertEvents(statusFilter, siteId || undefined);
      setEvents(ev.events);
      if (!isShare) {
        const [r, sl] = await Promise.all([api.listAlertRules(), api.listAlertSilences()]);
        setRules(r.rules);
        setSilences(sl.silences);
      }
      if (isAdmin) {
        const ch = await api.listNotificationChannels();
        setChannels(ch.channels);
      }
    } catch (e) {
      setMsg({ type: "err", text: e instanceof Error ? e.message : "加载告警数据失败" });
    }
  };

  useEffect(() => {
    void load();
    const timer = window.setInterval(() => void load(), 15000);
    return () => window.clearInterval(timer);
  }, [statusFilter, siteId]);

  const handleToggleRule = async (r: AlertRule) => {
    try {
      await api.updateAlertRule(r.id, { ...r, enabled: !r.enabled });
      setMsg({ type: "ok", text: `规则「${r.name}」已${r.enabled ? "禁用" : "启用"}` });
      await load();
    } catch (e) {
      setMsg({ type: "err", text: e instanceof Error ? e.message : "更新失败" });
    }
  };

  const handleCreateRule = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      const scope_filter: Record<string, string> = {};
      if (scopeZone.trim()) scope_filter.zone_name = scopeZone.trim();
      await api.createAlertRule({
        name: ruleName,
        metric_type: metricType,
        threshold: Number(threshold),
        for_duration_sec: Number(forSec),
        severity,
        scope_filter,
        enabled: true,
      });
      setRuleName("");
      setScopeZone("");
      setMsg({ type: "ok", text: "告警规则已创建" });
      await load();
    } catch (e) {
      setMsg({ type: "err", text: e instanceof Error ? e.message : "创建规则失败" });
    }
  };

  const handleCreateSilence = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      const matchers: Record<string, string> = {};
      if (silenceIP.trim()) matchers.bmc_ip = silenceIP.trim();
      if (silenceRule.trim()) matchers.rule_name = silenceRule.trim();
      await api.createAlertSilence({
        matchers,
        duration_minutes: Number(silenceDuration),
        comment: silenceComment || "维护窗口静默",
      });
      setSilenceIP("");
      setSilenceRule("");
      setSilenceComment("");
      setMsg({ type: "ok", text: "维护静默窗口已生效" });
      await load();
    } catch (e) {
      setMsg({ type: "err", text: e instanceof Error ? e.message : "创建静默失败" });
    }
  };

  const handleCreateChannel = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      const config: Record<string, string> =
        chType === "smtp"
          ? { host: smtpHost, port: smtpPort, from: smtpFrom, to: smtpTo, username: smtpUser, password: smtpPass }
          : chType === "webhook"
            ? { webhook_url: chWebhook, bearer_token: chSecret }
            : { webhook_url: chWebhook, secret: chSecret };
      await api.createNotificationChannel({ name: chName, type: chType, config, enabled: true });
      setChName("");
      setChWebhook("");
      setChSecret("");
      setMsg({ type: "ok", text: "通知渠道已加密保存，可点击「测试发送」验证连通性" });
      await load();
    } catch (e) {
      setMsg({ type: "err", text: e instanceof Error ? e.message : "创建渠道失败" });
    }
  };

  const handleTestChannel = async (ch: NotificationChannel) => {
    setMsg(null);
    try {
      const res = await api.testNotificationChannel(ch.id);
      setMsg({ type: "ok", text: `${ch.name}：${res.message || "发送成功"}` });
    } catch (e) {
      setMsg({ type: "err", text: `${ch.name} 测试失败：${e instanceof Error ? e.message : "未知错误"}` });
    }
  };

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h2 className="text-sm font-semibold text-slate-100">自研告警中心</h2>
          <p className="text-xs text-slate-400">
            基于 NATS 实时流评估的状态机（Pending 防抖 → Firing → Resolved），支持维护静默与多渠道通知
          </p>
        </div>
        <button
          onClick={() => void load()}
          className="inline-flex items-center gap-1.5 rounded-lg border border-slate-700 bg-slate-900 px-3 py-1.5 text-xs text-slate-300 hover:bg-slate-800"
        >
          <RefreshCw className="h-3.5 w-3.5" />
          刷新
        </button>
      </div>

      {msg && (
        <div
          className={`rounded-lg border px-4 py-2.5 text-xs ${
            msg.type === "ok"
              ? "border-emerald-500/40 bg-emerald-500/10 text-emerald-300"
              : "border-rose-500/40 bg-rose-500/10 text-rose-300"
          }`}
        >
          {msg.text}
        </div>
      )}

      {/* 子 Tab */}
      <div className="flex flex-wrap gap-2 border-b border-slate-800 pb-2">
        <SubTab active={tab === "events"} onClick={() => setTab("events")} icon={<ShieldAlert className="h-3.5 w-3.5" />} label={`告警记录 (${events.length})`} />
        {!isShare && (
          <>
            <SubTab active={tab === "rules"} onClick={() => setTab("rules")} icon={<Bell className="h-3.5 w-3.5" />} label={`告警规则 (${rules.length})`} />
            <SubTab active={tab === "silences"} onClick={() => setTab("silences")} icon={<BellOff className="h-3.5 w-3.5" />} label={`维护静默 (${silences.length})`} />
          </>
        )}
        {isAdmin && (
          <SubTab active={tab === "channels"} onClick={() => setTab("channels")} icon={<Send className="h-3.5 w-3.5" />} label={`通知渠道 (${channels.length})`} />
        )}
      </div>

      {/* Tab 1: 活跃与历史告警 */}
      {tab === "events" && (
        <div className="rounded-xl border border-slate-800 bg-slate-900/70">
          <div className="flex items-center justify-between border-b border-slate-800 p-4">
            <h3 className="text-sm font-semibold text-slate-100">活跃与历史告警</h3>
            <div className="flex gap-1.5">
              {(["all", "firing", "resolved"] as const).map((st) => (
                <button
                  key={st}
                  onClick={() => setStatusFilter(st)}
                  className={`rounded-md px-2.5 py-1 text-xs ${
                    statusFilter === st
                      ? "border border-sky-500/40 bg-sky-500/20 text-sky-300"
                      : "border border-slate-800 bg-slate-950 text-slate-400"
                  }`}
                >
                  {st === "all" ? "全部" : st === "firing" ? "触发中" : "已恢复"}
                </button>
              ))}
            </div>
          </div>
          <div className="overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead className="border-b border-slate-800 bg-slate-950/60 text-slate-400">
                <tr>
                  <th className="px-4 py-2.5 font-medium">状态</th>
                  <th className="px-4 py-2.5 font-medium">级别</th>
                  <th className="px-4 py-2.5 font-medium">规则</th>
                  <th className="px-4 py-2.5 font-medium">目标服务器</th>
                  <th className="px-4 py-2.5 font-medium">告警详情</th>
                  <th className="px-4 py-2.5 font-medium">触发 / 恢复时间</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-800/70">
                {events.map((ev) => (
                  <tr key={ev.id} className="hover:bg-slate-800/30">
                    <td className="px-4 py-2.5">
                      <span
                        className={`rounded-full px-2 py-0.5 text-[11px] font-medium ${
                          ev.status === "firing"
                            ? "bg-rose-500/20 text-rose-300 border border-rose-500/30"
                            : "bg-emerald-500/15 text-emerald-300"
                        }`}
                      >
                        {ev.status === "firing" ? "触发中" : "已恢复"}
                      </span>
                    </td>
                    <td className="px-4 py-2.5">
                      <span className={ev.severity === "critical" ? "text-rose-400 font-medium" : "text-amber-300"}>
                        {ev.severity}
                      </span>
                    </td>
                    <td className="px-4 py-2.5 font-medium text-slate-200">{ev.rule_name || "—"}</td>
                    <td className="px-4 py-2.5">
                      {ev.server_id ? (
                        <button
                          onClick={() => onSelectServer(ev.server_id!)}
                          className="font-mono text-sky-300 hover:underline"
                        >
                          {ev.bmc_ip || ev.server_id}
                        </button>
                      ) : (
                        <span className="text-slate-400">全局/Zone</span>
                      )}
                    </td>
                    <td className="px-4 py-2.5 text-slate-300">{ev.summary}</td>
                    <td className="whitespace-nowrap px-4 py-2.5 font-mono text-[11px] text-slate-400">
                      <div>起 {new Date(ev.started_at).toLocaleString("zh-CN")}</div>
                      {ev.resolved_at && <div className="text-emerald-400">止 {new Date(ev.resolved_at).toLocaleString("zh-CN")}</div>}
                    </td>
                  </tr>
                ))}
                {events.length === 0 && (
                  <tr>
                    <td colSpan={6} className="px-4 py-10 text-center text-slate-500">
                      当前无告警记录，硬件运行健康
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
        </div>
      )}

      {/* Tab 2: 告警规则 */}
      {tab === "rules" && (
        <div className="space-y-4">
          {isOperator && (
            <form
              onSubmit={handleCreateRule}
              className="grid grid-cols-2 gap-3 rounded-xl border border-slate-800 bg-slate-900/70 p-4 md:grid-cols-6"
            >
              <input
                required
                placeholder="规则名称"
                value={ruleName}
                onChange={(e) => setRuleName(e.target.value)}
                className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-2.5 text-xs text-slate-100"
              />
              <select
                value={metricType}
                onChange={(e) => setMetricType(e.target.value)}
                className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-2 text-xs text-slate-100"
              >
                {METRIC_OPTIONS.map((m) => (
                  <option key={m.value} value={m.value}>
                    {m.label}
                  </option>
                ))}
              </select>
              <input
                type="number"
                step="0.5"
                value={threshold}
                onChange={(e) => setThreshold(Number(e.target.value))}
                placeholder="阈值"
                className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-2.5 text-xs text-slate-100"
              />
              <input
                type="number"
                min={0}
                value={forSec}
                onChange={(e) => setForSec(Number(e.target.value))}
                placeholder="持续秒数 (for)"
                className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-2.5 text-xs text-slate-100"
              />
              <div className="flex gap-1.5">
                <select
                  value={severity}
                  onChange={(e) => setSeverity(e.target.value as "warning" | "critical")}
                  className="h-8 flex-1 rounded-lg border border-slate-700 bg-slate-950 px-2 text-xs text-slate-100"
                >
                  <option value="warning">warning</option>
                  <option value="critical">critical</option>
                </select>
                <input
                  placeholder="限定 Zone(可选)"
                  value={scopeZone}
                  onChange={(e) => setScopeZone(e.target.value)}
                  className="h-8 w-24 rounded-lg border border-slate-700 bg-slate-950 px-2 text-xs text-slate-100"
                />
              </div>
              <button
                type="submit"
                className="inline-flex h-8 items-center justify-center gap-1 rounded-lg bg-sky-600 px-3 text-xs font-medium text-white hover:bg-sky-500"
              >
                <Plus className="h-3.5 w-3.5" />
                新增规则
              </button>
            </form>
          )}

          <div className="rounded-xl border border-slate-800 bg-slate-900/70 overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead className="border-b border-slate-800 bg-slate-950/60 text-slate-400">
                <tr>
                  <th className="px-4 py-2.5 font-medium">规则名称</th>
                  <th className="px-4 py-2.5 font-medium">指标类型</th>
                  <th className="px-4 py-2.5 font-medium">阈值 / 防抖</th>
                  <th className="px-4 py-2.5 font-medium">级别</th>
                  <th className="px-4 py-2.5 font-medium">作用域</th>
                  <th className="px-4 py-2.5 text-right font-medium">状态与操作</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-800/70">
                {rules.map((r) => (
                  <tr key={r.id}>
                    <td className="px-4 py-2.5 font-medium text-slate-100">{r.name}</td>
                    <td className="px-4 py-2.5 font-mono text-slate-400">{r.metric_type}</td>
                    <td className="px-4 py-2.5 font-mono text-slate-300">
                      {r.threshold} / {r.for_duration_sec}s
                    </td>
                    <td className="px-4 py-2.5">
                      <span className={r.severity === "critical" ? "text-rose-400" : "text-amber-300"}>{r.severity}</span>
                    </td>
                    <td className="px-4 py-2.5 font-mono text-[11px] text-slate-400">
                      {Object.keys(r.scope_filter || {}).length ? JSON.stringify(r.scope_filter) : "全局"}
                    </td>
                    <td className="px-4 py-2.5 text-right">
                      {isOperator ? (
                        <div className="inline-flex items-center gap-2">
                          <button
                            onClick={() => void handleToggleRule(r)}
                            className={`rounded px-2 py-0.5 text-[11px] ${
                              r.enabled
                                ? "bg-emerald-500/15 text-emerald-300 border border-emerald-500/30"
                                : "bg-slate-800 text-slate-400 border border-slate-700"
                            }`}
                          >
                            {r.enabled ? "已启用" : "已禁用"}
                          </button>
                          <button
                            onClick={async () => {
                              await api.deleteAlertRule(r.id);
                              await load();
                            }}
                            className="rounded border border-rose-500/40 p-1 text-rose-300 hover:bg-rose-500/15"
                          >
                            <Trash2 className="h-3 w-3" />
                          </button>
                        </div>
                      ) : (
                        <span className="text-slate-400">{r.enabled ? "已启用" : "已禁用"}</span>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      )}

      {/* Tab 3: 维护静默 */}
      {tab === "silences" && (
        <div className="space-y-4">
          {isOperator && (
            <form
              onSubmit={handleCreateSilence}
              className="grid grid-cols-2 gap-3 rounded-xl border border-slate-800 bg-slate-900/70 p-4 md:grid-cols-5"
            >
              <input
                placeholder="匹配 BMC IP（留空=全部）"
                value={silenceIP}
                onChange={(e) => setSilenceIP(e.target.value)}
                className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-2.5 text-xs text-slate-100"
              />
              <input
                placeholder="匹配规则名（留空=全部）"
                value={silenceRule}
                onChange={(e) => setSilenceRule(e.target.value)}
                className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-2.5 text-xs text-slate-100"
              />
              <select
                value={silenceDuration}
                onChange={(e) => setSilenceDuration(Number(e.target.value))}
                className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-2.5 text-xs text-slate-100"
              >
                <option value={60}>静默 1 小时</option>
                <option value={240}>静默 4 小时</option>
                <option value={1440}>静默 24 小时</option>
              </select>
              <input
                placeholder="维护原因备注"
                value={silenceComment}
                onChange={(e) => setSilenceComment(e.target.value)}
                className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-2.5 text-xs text-slate-100"
              />
              <button
                type="submit"
                className="h-8 rounded-lg bg-sky-600 px-3 text-xs font-medium text-white hover:bg-sky-500"
              >
                创建维护静默
              </button>
            </form>
          )}

          <div className="rounded-xl border border-slate-800 bg-slate-900/70 overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead className="border-b border-slate-800 bg-slate-950/60 text-slate-400">
                <tr>
                  <th className="px-4 py-2.5 font-medium">匹配条件</th>
                  <th className="px-4 py-2.5 font-medium">生效时段</th>
                  <th className="px-4 py-2.5 font-medium">备注 / 创建人</th>
                  <th className="px-4 py-2.5 text-right font-medium">操作</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-800/70">
                {silences.map((sl) => (
                  <tr key={sl.id}>
                    <td className="px-4 py-2.5 font-mono text-sky-300">
                      {Object.keys(sl.matchers || {}).length ? JSON.stringify(sl.matchers) : "全局静默"}
                    </td>
                    <td className="px-4 py-2.5 font-mono text-[11px] text-slate-400">
                      {new Date(sl.starts_at).toLocaleString("zh-CN")} → {new Date(sl.ends_at).toLocaleString("zh-CN")}
                    </td>
                    <td className="px-4 py-2.5 text-slate-300">
                      {sl.comment || "—"} <span className="text-slate-500">({sl.created_by})</span>
                    </td>
                    <td className="px-4 py-2.5 text-right">
                      {isOperator && (
                        <button
                          onClick={async () => {
                            await api.deleteAlertSilence(sl.id);
                            await load();
                          }}
                          className="rounded border border-rose-500/40 px-2 py-0.5 text-[11px] text-rose-300 hover:bg-rose-500/15"
                        >
                          解除
                        </button>
                      )}
                    </td>
                  </tr>
                ))}
                {silences.length === 0 && (
                  <tr>
                    <td colSpan={4} className="px-4 py-8 text-center text-slate-500">
                      暂无维护静默规则
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
        </div>
      )}

      {/* Tab 4: 通知渠道（Admin） */}
      {tab === "channels" && isAdmin && (
        <div className="space-y-4">
          <form onSubmit={handleCreateChannel} className="space-y-3 rounded-xl border border-slate-800 bg-slate-900/70 p-4">
            <div className="grid grid-cols-1 gap-3 md:grid-cols-4">
              <input
                required
                placeholder="渠道名称（如 运维钉钉群）"
                value={chName}
                onChange={(e) => setChName(e.target.value)}
                className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-2.5 text-xs text-slate-100"
              />
              <select
                value={chType}
                onChange={(e) => setChType(e.target.value as NotificationChannel["type"])}
                className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-2.5 text-xs text-slate-100"
              >
                <option value="dingtalk">钉钉机器人（官方加签）</option>
                <option value="wecom">企业微信机器人（UTF-8 字节安全）</option>
                <option value="feishu">飞书机器人（官方加签）</option>
                <option value="webhook">通用 JSON Webhook</option>
                <option value="smtp">SMTP 邮件</option>
              </select>
              {chType !== "smtp" ? (
                <>
                  <input
                    required
                    placeholder="Webhook URL"
                    value={chWebhook}
                    onChange={(e) => setChWebhook(e.target.value)}
                    className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-2.5 text-xs text-slate-100"
                  />
                  <input
                    type="password"
                    placeholder={chType === "webhook" ? "Bearer Token (可选)" : "加签密钥 SEC... (可选)"}
                    value={chSecret}
                    onChange={(e) => setChSecret(e.target.value)}
                    className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-2.5 text-xs text-slate-100"
                  />
                </>
              ) : (
                <>
                  <input
                    required
                    placeholder="SMTP Host (如 smtp.exmail.qq.com)"
                    value={smtpHost}
                    onChange={(e) => setSmtpHost(e.target.value)}
                    className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-2.5 text-xs text-slate-100"
                  />
                  <input
                    placeholder="端口 (587)"
                    value={smtpPort}
                    onChange={(e) => setSmtpPort(e.target.value)}
                    className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-2.5 text-xs text-slate-100"
                  />
                </>
              )}
            </div>
            {chType === "smtp" && (
              <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
                <input required placeholder="发件人 From" value={smtpFrom} onChange={(e) => setSmtpFrom(e.target.value)} className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-2.5 text-xs text-slate-100" />
                <input required placeholder="收件人 To（逗号分隔）" value={smtpTo} onChange={(e) => setSmtpTo(e.target.value)} className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-2.5 text-xs text-slate-100" />
                <input placeholder="SMTP 用户名" value={smtpUser} onChange={(e) => setSmtpUser(e.target.value)} className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-2.5 text-xs text-slate-100" />
                <input type="password" placeholder="SMTP 密码/授权码" value={smtpPass} onChange={(e) => setSmtpPass(e.target.value)} className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-2.5 text-xs text-slate-100" />
              </div>
            )}
            <button type="submit" className="inline-flex h-8 items-center gap-1 rounded-lg bg-sky-600 px-4 text-xs font-medium text-white hover:bg-sky-500">
              <Plus className="h-3.5 w-3.5" />
              保存通知渠道（加密落库）
            </button>
          </form>

          <div className="rounded-xl border border-slate-800 bg-slate-900/70 overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead className="border-b border-slate-800 bg-slate-950/60 text-slate-400">
                <tr>
                  <th className="px-4 py-2.5 font-medium">渠道名称</th>
                  <th className="px-4 py-2.5 font-medium">类型</th>
                  <th className="px-4 py-2.5 font-medium">脱敏配置</th>
                  <th className="px-4 py-2.5 text-right font-medium">操作</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-800/70">
                {channels.map((ch) => (
                  <tr key={ch.id}>
                    <td className="px-4 py-2.5 font-medium text-slate-100">{ch.name}</td>
                    <td className="px-4 py-2.5 font-mono text-sky-300">{ch.type}</td>
                    <td className="px-4 py-2.5 font-mono text-[11px] text-slate-400">{JSON.stringify(ch.config)}</td>
                    <td className="px-4 py-2.5 text-right">
                      <div className="inline-flex items-center gap-2">
                        <button
                          onClick={() => void handleTestChannel(ch)}
                          className="inline-flex items-center gap-1 rounded border border-sky-500/40 bg-sky-500/10 px-2.5 py-1 text-[11px] text-sky-300 hover:bg-sky-500/20"
                        >
                          <Send className="h-3 w-3" />
                          测试发送
                        </button>
                        <button
                          onClick={async () => {
                            await api.deleteNotificationChannel(ch.id);
                            await load();
                          }}
                          className="rounded border border-rose-500/40 p-1 text-rose-300 hover:bg-rose-500/15"
                        >
                          <Trash2 className="h-3 w-3" />
                        </button>
                      </div>
                    </td>
                  </tr>
                ))}
                {channels.length === 0 && (
                  <tr>
                    <td colSpan={4} className="px-4 py-8 text-center text-slate-500">
                      尚未配置通知渠道（告警仍会持久化展示在告警中心）
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
        </div>
      )}
    </div>
  );
}

function SubTab({
  active,
  onClick,
  icon,
  label,
}: {
  active: boolean;
  onClick: () => void;
  icon: React.ReactNode;
  label: string;
}) {
  return (
    <button
      onClick={onClick}
      className={`inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium transition ${
        active ? "border border-sky-500/40 bg-sky-600/20 text-sky-300" : "text-slate-400 hover:bg-slate-900 hover:text-slate-200"
      }`}
    >
      {icon}
      {label}
    </button>
  );
}
