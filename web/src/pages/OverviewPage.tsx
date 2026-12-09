import { useEffect, useMemo, useState } from "react";
import { Activity, AlertTriangle, Cpu, Flame, Power, RefreshCw, Search, Thermometer, Zap } from "lucide-react";
import { api } from "../api";
import type { OverviewSummary, PowerSeriesPoint, ServerItem } from "../types";
import { EChartBox } from "../components/EChartBox";
import { fmtNum, fmtTimeShort, StatusBadge } from "../components/StatusBadge";

interface Props {
  siteId: string;
  range: string;
  onSelectServer: (id: string) => void;
}

export function OverviewPage({ siteId, range, onSelectServer }: Props) {
  const [summary, setSummary] = useState<OverviewSummary | null>(null);
  const [points, setPoints] = useState<PowerSeriesPoint[]>([]);
  const [servers, setServers] = useState<ServerItem[]>([]);
  const [query, setQuery] = useState("");
  const [statusFilter, setStatusFilter] = useState<string>("all");
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");

  const load = async () => {
    try {
      setError("");
      const [s, p, srv] = await Promise.all([
        api.getOverviewSummary(range, siteId || undefined),
        api.getOverviewPowerSeries(range, siteId || undefined),
        api.listServers(siteId || undefined),
      ]);
      setSummary(s);
      setPoints(p.points);
      setServers(srv.servers);
    } catch (e) {
      setError(e instanceof Error ? e.message : "加载总览失败");
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    setLoading(true);
    void load();
    const timer = window.setInterval(() => void load(), 15000);
    return () => window.clearInterval(timer);
  }, [siteId, range]);

  const filteredServers = useMemo(() => {
    const q = query.trim().toLowerCase();
    return servers.filter((s) => {
      const st = s.live?.status || "unknown";
      if (statusFilter !== "all" && st !== statusFilter) return false;
      if (!q) return true;
      return (
        s.bmc_ip.toLowerCase().includes(q) ||
        s.hostname.toLowerCase().includes(q) ||
        (s.rack_name || "").toLowerCase().includes(q) ||
        (s.asset?.vendor || "").toLowerCase().includes(q) ||
        (s.asset?.model || "").toLowerCase().includes(q)
      );
    });
  }, [servers, query, statusFilter]);

  const powerChartOption = useMemo(() => {
    const xs = points.map((p) => fmtTimeShort(p.time));
    return {
      backgroundColor: "transparent",
      tooltip: { trigger: "axis" },
      legend: { top: 0, textStyle: { color: "#94a3b8" } },
      grid: { left: 54, right: 54, top: 38, bottom: 28 },
      xAxis: {
        type: "category",
        data: xs,
        axisLabel: { color: "#94a3b8", fontSize: 11 },
        axisLine: { lineStyle: { color: "#334155" } },
      },
      yAxis: [
        {
          type: "value",
          name: "总功耗 (W)",
          nameTextStyle: { color: "#94a3b8", fontSize: 11 },
          axisLabel: { color: "#94a3b8", fontSize: 11 },
          splitLine: { lineStyle: { color: "#1e293b" } },
        },
        {
          type: "value",
          name: "进风 (°C)",
          nameTextStyle: { color: "#94a3b8", fontSize: 11 },
          axisLabel: { color: "#94a3b8", fontSize: 11 },
          splitLine: { show: false },
        },
      ],
      series: [
        {
          name: "机房总功耗 (W)",
          type: "line",
          smooth: true,
          showSymbol: false,
          areaStyle: { color: "rgba(56, 189, 248, 0.16)" },
          lineStyle: { color: "#38bdf8", width: 2 },
          data: points.map((p) => Number(p.total_power_watts.toFixed(1))),
        },
        {
          name: "平均进风温度 (°C)",
          type: "line",
          yAxisIndex: 1,
          smooth: true,
          showSymbol: false,
          lineStyle: { color: "#34d399", width: 1.8, type: "dashed" },
          data: points.map((p) => (p.avg_inlet_temp_c !== null ? Number(p.avg_inlet_temp_c.toFixed(1)) : null)),
        },
      ],
    };
  }, [points]);

  return (
    <div className="space-y-6">
      {error && (
        <div className="rounded-lg border border-rose-500/40 bg-rose-500/10 px-4 py-3 text-sm text-rose-300">
          {error}
        </div>
      )}

      {/* 顶部 KPI 卡片 */}
      <div className="grid grid-cols-2 gap-4 lg:grid-cols-4">
        <KpiCard
          icon={<Activity className="h-4 w-4 text-sky-400" />}
          label="服务器总数 / 在线"
          value={`${summary?.total_servers ?? "—"}`}
          sub={`在线 ${summary?.online_servers ?? 0} · 部分异常 ${summary?.partial_servers ?? 0} · 失联 ${summary?.down_servers ?? 0}`}
          tone={(summary?.down_servers ?? 0) > 0 ? "danger" : "default"}
        />
        <KpiCard
          icon={<Zap className="h-4 w-4 text-amber-400" />}
          label="实时总功耗"
          value={summary ? `${(summary.total_power_watts / 1000).toFixed(2)} kW` : "—"}
          sub={`${Math.round(summary?.total_power_watts ?? 0)} W · 已开机 ${summary?.powered_on_servers ?? 0} 台`}
        />
        <KpiCard
          icon={<Power className="h-4 w-4 text-emerald-400" />}
          label={`累计耗电量 (${summary?.range_label ?? range})`}
          value={summary ? `${summary.energy_kwh.toFixed(2)} kWh` : "—"}
          sub={
            summary
              ? `电费 ¥${summary.estimated_cost.toFixed(2)} · 碳排 ${summary.carbon_kg.toFixed(2)} kg`
              : "逐样本精准积分"
          }
        />
        <KpiCard
          icon={<Thermometer className="h-4 w-4 text-cyan-400" />}
          label="进风最低温 / 平均 ΔT"
          value={`${fmtNum(summary?.min_inlet_temp_c, 1, "°C")}`}
          sub={`平均温差 ΔT ${fmtNum(summary?.avg_delta_t_c, 1, "°C")} · PSU 效率 ${fmtNum(summary?.avg_psu_efficiency_pct, 1, "%")}`}
        />
        <KpiCard
          icon={<Flame className="h-4 w-4 text-orange-400" />}
          label="CPU 最高温度"
          value={fmtNum(summary?.max_cpu_temp_c, 1, "°C")}
          sub={`全机房已识别 ${summary?.total_cpus ?? 0} 颗 CPU`}
        />
        <KpiCard
          icon={<Cpu className="h-4 w-4 text-violet-400" />}
          label="GPU 最高温度"
          value={fmtNum(summary?.max_gpu_temp_c, 1, "°C")}
          sub={`全机房已识别 ${summary?.total_gpus ?? 0} 片 GPU`}
        />
        <KpiCard
          icon={<AlertTriangle className="h-4 w-4 text-rose-400" />}
          label="异常传感器数"
          value={`${summary?.abnormal_sensor_total ?? 0}`}
          sub="实时 Warning / Critical 硬件探头"
          tone={(summary?.abnormal_sensor_total ?? 0) > 0 ? "danger" : "default"}
        />
        <div className="flex flex-col justify-between rounded-xl border border-slate-800 bg-slate-900/70 p-4">
          <div className="flex items-center justify-between text-xs text-slate-400">
            <span>刷新控制</span>
            <RefreshCw className={`h-4 w-4 ${loading ? "animate-spin text-sky-400" : "text-slate-500"}`} />
          </div>
          <div className="mt-2 text-sm text-slate-300">每 15 秒自动同步 TimescaleDB</div>
          <button
            onClick={() => void load()}
            className="mt-3 w-fit rounded-lg border border-slate-700 bg-slate-800 px-3 py-1 text-xs font-medium text-slate-200 hover:bg-slate-700"
          >
            立即刷新
          </button>
        </div>
      </div>

      {/* 功耗与进风趋势图 */}
      <div className="rounded-xl border border-slate-800 bg-slate-900/70 p-5">
        <div className="mb-3 flex items-center justify-between">
          <div>
            <h2 className="text-sm font-semibold text-slate-100">机房能耗与热力趋势</h2>
            <p className="text-xs text-slate-400">按时间桶单机均功率聚合，避免样本叠加失真</p>
          </div>
          <span className="text-xs text-slate-500">{points.length} 个数据桶</span>
        </div>
        {points.length > 0 ? (
          <EChartBox option={powerChartOption} height={260} />
        ) : (
          <div className="flex h-60 items-center justify-center text-sm text-slate-500">
            等待采集器上报首批遥测数据…
          </div>
        )}
      </div>

      {/* 设备清单 */}
      <div className="rounded-xl border border-slate-800 bg-slate-900/70">
        <div className="flex flex-wrap items-center justify-between gap-3 border-b border-slate-800 p-4">
          <div>
            <h2 className="text-sm font-semibold text-slate-100">服务器清单（点击行下钻详情）</h2>
            <p className="text-xs text-slate-400">失联与无功耗读数如实展示，不以 0 冒充</p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <div className="relative">
              <Search className="pointer-events-none absolute left-2.5 top-2 h-4 w-4 text-slate-500" />
              <input
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder="搜 IP / 主机名 / 机柜 / 机型..."
                className="h-8 w-56 rounded-lg border border-slate-700 bg-slate-950 pl-8 pr-3 text-xs text-slate-100 placeholder:text-slate-500 focus:border-sky-500 focus:outline-none"
              />
            </div>
            {(["all", "up", "partial", "down"] as const).map((st) => (
              <button
                key={st}
                onClick={() => setStatusFilter(st)}
                className={`rounded-lg px-2.5 py-1 text-xs font-medium ${
                  statusFilter === st
                    ? "bg-sky-500/20 text-sky-300 border border-sky-500/40"
                    : "border border-slate-800 bg-slate-950 text-slate-400 hover:text-slate-200"
                }`}
              >
                {st === "all" ? "全部" : st === "up" ? "在线" : st === "partial" ? "部分异常" : "失联"}
              </button>
            ))}
          </div>
        </div>

        <div className="overflow-x-auto">
          <table className="w-full text-left text-xs">
            <thead className="border-b border-slate-800 bg-slate-950/60 text-slate-400">
              <tr>
                <th className="px-4 py-3 font-medium">BMC IP / 主机名</th>
                <th className="px-4 py-3 font-medium">状态</th>
                <th className="px-4 py-3 font-medium">位置</th>
                <th className="px-4 py-3 font-medium">硬件型号</th>
                <th className="px-4 py-3 font-medium text-right">功耗</th>
                <th className="px-4 py-3 font-medium text-right">进风</th>
                <th className="px-4 py-3 font-medium text-right">CPU 最高</th>
                <th className="px-4 py-3 font-medium text-right">GPU 最高</th>
                <th className="px-4 py-3 font-medium text-right">协议 / 耗时</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-800/80">
              {filteredServers.map((s) => (
                <tr
                  key={s.id}
                  onClick={() => onSelectServer(s.id)}
                  className="cursor-pointer transition hover:bg-slate-800/40"
                >
                  <td className="px-4 py-3">
                    <div className="font-mono font-medium text-sky-300">{s.bmc_ip}</div>
                    <div className="text-[11px] text-slate-500">{s.hostname || "未命名"}</div>
                  </td>
                  <td className="px-4 py-3">
                    <StatusBadge status={s.live?.status} />
                  </td>
                  <td className="px-4 py-3 text-slate-300">
                    <div>{s.rack_name ? `${s.rack_name}${s.u_pos ? ` · U${s.u_pos}` : ""}` : "—"}</div>
                    <div className="text-[11px] text-slate-500">{s.zone_name}</div>
                  </td>
                  <td className="px-4 py-3 text-slate-300">
                    <div>{s.asset?.model || "—"}</div>
                    <div className="text-[11px] text-slate-500">{s.asset?.vendor || s.protocol_mode}</div>
                  </td>
                  <td className="px-4 py-3 text-right font-mono text-slate-200">
                    {fmtNum(s.live?.total_power_watts, 0, " W")}
                  </td>
                  <td className="px-4 py-3 text-right font-mono text-slate-200">
                    {fmtNum(s.live?.inlet_temp_c, 1, "°C")}
                  </td>
                  <td className="px-4 py-3 text-right font-mono text-slate-200">
                    {fmtNum(s.live?.max_cpu_temp_c, 1, "°C")}
                  </td>
                  <td className="px-4 py-3 text-right font-mono text-slate-200">
                    {fmtNum(s.live?.max_gpu_temp_c, 1, "°C")}
                  </td>
                  <td className="px-4 py-3 text-right text-slate-400">
                    <div>{s.live?.protocol_used || s.protocol_mode}</div>
                    <div className="font-mono text-[11px] text-slate-500">
                      {s.live ? `${s.live.scrape_duration_ms} ms` : "—"}
                    </div>
                  </td>
                </tr>
              ))}
              {filteredServers.length === 0 && (
                <tr>
                  <td colSpan={9} className="px-4 py-10 text-center text-slate-500">
                    暂无匹配的服务器
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </div>
    </div>
  );
}

function KpiCard({
  icon,
  label,
  value,
  sub,
  tone = "default",
}: {
  icon: React.ReactNode;
  label: string;
  value: string;
  sub: string;
  tone?: "default" | "danger";
}) {
  return (
    <div
      className={`rounded-xl border p-4 ${
        tone === "danger"
          ? "border-rose-500/40 bg-rose-950/20"
          : "border-slate-800 bg-slate-900/70"
      }`}
    >
      <div className="flex items-center justify-between text-xs text-slate-400">
        <span>{label}</span>
        {icon}
      </div>
      <div className="mt-2 font-mono text-2xl font-semibold tracking-tight text-slate-100">{value}</div>
      <div className="mt-1 text-xs text-slate-400">{sub}</div>
    </div>
  );
}
