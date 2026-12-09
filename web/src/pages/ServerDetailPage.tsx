import { useEffect, useMemo, useState } from "react";
import { ArrowLeft, Cpu, HardDrive, RefreshCw, ShieldAlert } from "lucide-react";
import { api } from "../api";
import type { HostMetricPoint, SensorSeries, ServerItem } from "../types";
import { EChartBox } from "../components/EChartBox";
import { fmtNum, fmtTimeShort, StatusBadge } from "../components/StatusBadge";

interface Props {
  serverId: string;
  range: string;
  onBack: () => void;
}

export function ServerDetailPage({ serverId, range, onBack }: Props) {
  const [server, setServer] = useState<ServerItem | null>(null);
  const [metrics, setMetrics] = useState<HostMetricPoint[]>([]);
  const [sensors, setSensors] = useState<SensorSeries[]>([]);
  const [catFilter, setCatFilter] = useState("all");
  const [error, setError] = useState("");

  const load = async () => {
    try {
      setError("");
      const [s, m, sen] = await Promise.all([
        api.getServer(serverId),
        api.getServerMetrics(serverId, range),
        api.getServerSensors(serverId, range),
      ]);
      setServer(s);
      setMetrics(m.points);
      setSensors(sen.sensors);
    } catch (e) {
      setError(e instanceof Error ? e.message : "加载单机详情失败");
    }
  };

  useEffect(() => {
    void load();
    const timer = window.setInterval(() => void load(), 15000);
    return () => window.clearInterval(timer);
  }, [serverId, range]);

  const tempChartOption = useMemo(() => {
    const xs = metrics.map((p) => fmtTimeShort(p.time));
    return {
      backgroundColor: "transparent",
      tooltip: { trigger: "axis" },
      legend: { top: 0, textStyle: { color: "#94a3b8" } },
      grid: { left: 48, right: 24, top: 36, bottom: 26 },
      xAxis: { type: "category", data: xs, axisLabel: { color: "#94a3b8", fontSize: 11 } },
      yAxis: {
        type: "value",
        name: "°C",
        nameTextStyle: { color: "#94a3b8" },
        axisLabel: { color: "#94a3b8" },
        splitLine: { lineStyle: { color: "#1e293b" } },
      },
      series: [
        {
          name: "CPU 最高温",
          type: "line",
          smooth: true,
          showSymbol: false,
          lineStyle: { color: "#fb923c", width: 2 },
          data: metrics.map((p) => (p.max_cpu_temp_c !== null ? Number(p.max_cpu_temp_c.toFixed(1)) : null)),
        },
        {
          name: "GPU 最高温",
          type: "line",
          smooth: true,
          showSymbol: false,
          lineStyle: { color: "#a78bfa", width: 2 },
          data: metrics.map((p) => (p.max_gpu_temp_c !== null ? Number(p.max_gpu_temp_c.toFixed(1)) : null)),
        },
        {
          name: "出风温度",
          type: "line",
          smooth: true,
          showSymbol: false,
          lineStyle: { color: "#f43f5e", width: 1.5, type: "dashed" },
          data: metrics.map((p) => (p.outlet_temp_c !== null ? Number(p.outlet_temp_c.toFixed(1)) : null)),
        },
        {
          name: "进风温度",
          type: "line",
          smooth: true,
          showSymbol: false,
          lineStyle: { color: "#34d399", width: 1.5 },
          data: metrics.map((p) => (p.inlet_temp_c !== null ? Number(p.inlet_temp_c.toFixed(1)) : null)),
        },
      ],
    };
  }, [metrics]);

  const powerChartOption = useMemo(() => {
    const xs = metrics.map((p) => fmtTimeShort(p.time));
    return {
      backgroundColor: "transparent",
      tooltip: { trigger: "axis" },
      grid: { left: 52, right: 24, top: 24, bottom: 26 },
      xAxis: { type: "category", data: xs, axisLabel: { color: "#94a3b8", fontSize: 11 } },
      yAxis: {
        type: "value",
        name: "W",
        nameTextStyle: { color: "#94a3b8" },
        axisLabel: { color: "#94a3b8" },
        splitLine: { lineStyle: { color: "#1e293b" } },
      },
      series: [
        {
          name: "整机功耗",
          type: "line",
          smooth: true,
          showSymbol: false,
          areaStyle: { color: "rgba(56, 189, 248, 0.16)" },
          lineStyle: { color: "#38bdf8", width: 2 },
          data: metrics.map((p) => (p.total_power_watts !== null ? Number(p.total_power_watts.toFixed(1)) : null)),
        },
      ],
    };
  }, [metrics]);

  const filteredSensors = useMemo(
    () => (catFilter === "all" ? sensors : sensors.filter((s) => s.category === catFilter)),
    [sensors, catFilter],
  );

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-3">
          <button
            onClick={onBack}
            className="inline-flex items-center gap-1.5 rounded-lg border border-slate-700 bg-slate-900 px-3 py-1.5 text-xs font-medium text-slate-200 hover:bg-slate-800"
          >
            <ArrowLeft className="h-3.5 w-3.5" />
            返回总览
          </button>
          <div>
            <div className="flex items-center gap-2.5">
              <h2 className="font-mono text-lg font-semibold text-slate-100">{server?.bmc_ip || "加载中..."}</h2>
              <StatusBadge status={server?.live?.status} />
            </div>
            <p className="text-xs text-slate-400">
              {server?.hostname || "未命名"} · {server?.site_name} / {server?.rack_name || "未分配机柜"} · Zone:{" "}
              {server?.zone_name}
            </p>
          </div>
        </div>
        <button
          onClick={() => void load()}
          className="inline-flex items-center gap-1.5 rounded-lg border border-slate-700 bg-slate-900 px-3 py-1.5 text-xs text-slate-300 hover:bg-slate-800"
        >
          <RefreshCw className="h-3.5 w-3.5" />
          刷新
        </button>
      </div>

      {error && (
        <div className="rounded-lg border border-rose-500/40 bg-rose-500/10 px-4 py-3 text-sm text-rose-300">
          {error}
        </div>
      )}

      {server?.live?.last_error && (
        <div className="flex items-start gap-2 rounded-lg border border-amber-500/40 bg-amber-500/10 px-4 py-3 text-xs text-amber-200">
          <ShieldAlert className="mt-0.5 h-4 w-4 shrink-0 text-amber-400" />
          <span>最近采集诊断：{server.live.last_error}</span>
        </div>
      )}

      {/* 硬件铭牌与实时关键指标 */}
      <div className="grid grid-cols-2 gap-4 lg:grid-cols-5">
        <InfoBox label="厂商 / 机型" value={server?.asset?.model || "—"} sub={server?.asset?.vendor || "等待资产同步"} />
        <InfoBox label="序列号 / 固件" value={server?.asset?.serial_number || "—"} sub={server?.asset?.bmc_firmware || "—"} />
        <InfoBox
          label="硬件规格"
          value={server?.asset ? `${server.asset.cpu_count} CPU · ${server.asset.gpu_count} GPU` : "—"}
          sub={server?.asset?.memory_total_gb ? `${server.asset.memory_total_gb} GB RAM` : server?.asset?.cpu_model || "—"}
        />
        <InfoBox
          label="电源与功耗"
          value={fmtNum(server?.live?.total_power_watts, 0, " W")}
          sub={`电源状态: ${server?.live?.power_state || "unknown"} · 效率 ${fmtNum(server?.live?.psu_efficiency_pct, 1, "%")}`}
        />
        <InfoBox
          label="温度快照"
          value={`CPU ${fmtNum(server?.live?.max_cpu_temp_c, 1, "°C")}`}
          sub={`进风 ${fmtNum(server?.live?.inlet_temp_c, 1, "°C")} · 出风 ${fmtNum(server?.live?.outlet_temp_c, 1, "°C")}`}
        />
      </div>

      {/* 双趋势图 */}
      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <div className="rounded-xl border border-slate-800 bg-slate-900/70 p-4">
          <div className="mb-2 flex items-center gap-2 text-sm font-semibold text-slate-100">
            <Cpu className="h-4 w-4 text-orange-400" />
            温度趋势 ({range})
          </div>
          <EChartBox option={tempChartOption} height={240} />
        </div>
        <div className="rounded-xl border border-slate-800 bg-slate-900/70 p-4">
          <div className="mb-2 flex items-center gap-2 text-sm font-semibold text-slate-100">
            <HardDrive className="h-4 w-4 text-sky-400" />
            整机功耗趋势 ({range})
          </div>
          <EChartBox option={powerChartOption} height={240} />
        </div>
      </div>

      {/* 全量传感器表 */}
      <div className="rounded-xl border border-slate-800 bg-slate-900/70">
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-slate-800 p-4">
          <h3 className="text-sm font-semibold text-slate-100">硬件传感器明细 ({filteredSensors.length})</h3>
          <div className="flex flex-wrap gap-1.5">
            {["all", "temperature", "fan", "voltage", "power", "discrete"].map((c) => (
              <button
                key={c}
                onClick={() => setCatFilter(c)}
                className={`rounded-md px-2.5 py-1 text-xs ${
                  catFilter === c
                    ? "border border-sky-500/40 bg-sky-500/20 text-sky-300"
                    : "border border-slate-800 bg-slate-950 text-slate-400 hover:text-slate-200"
                }`}
              >
                {c === "all"
                  ? "全部"
                  : c === "temperature"
                    ? "温度"
                    : c === "fan"
                      ? "风扇"
                      : c === "voltage"
                        ? "电压"
                        : c === "power"
                          ? "功耗"
                          : "离散"}
              </button>
            ))}
          </div>
        </div>
        <div className="overflow-x-auto">
          <table className="w-full text-left text-xs">
            <thead className="border-b border-slate-800 bg-slate-950/60 text-slate-400">
              <tr>
                <th className="px-4 py-2.5 font-medium">传感器标识</th>
                <th className="px-4 py-2.5 font-medium">分类</th>
                <th className="px-4 py-2.5 font-medium">健康状态</th>
                <th className="px-4 py-2.5 font-medium text-right">最新读数</th>
                <th className="px-4 py-2.5 font-medium text-right">样本点数</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-800/70">
              {filteredSensors.map((s) => (
                <tr key={s.key} className="hover:bg-slate-800/30">
                  <td className="px-4 py-2.5 font-mono text-slate-200">{s.key}</td>
                  <td className="px-4 py-2.5 text-slate-400">{s.category}</td>
                  <td className="px-4 py-2.5">
                    <span
                      className={`rounded-full px-2 py-0.5 text-[11px] font-medium ${
                        s.state === "ok"
                          ? "bg-emerald-500/15 text-emerald-300"
                          : s.state === "warning"
                            ? "bg-amber-500/15 text-amber-300"
                            : s.state === "critical"
                              ? "bg-rose-500/15 text-rose-300"
                              : "bg-slate-700/40 text-slate-400"
                      }`}
                    >
                      {s.state}
                    </span>
                  </td>
                  <td className="px-4 py-2.5 text-right font-mono text-slate-100">{fmtNum(s.latest, 2)}</td>
                  <td className="px-4 py-2.5 text-right font-mono text-slate-400">{s.points.length}</td>
                </tr>
              ))}
              {filteredSensors.length === 0 && (
                <tr>
                  <td colSpan={5} className="px-4 py-8 text-center text-slate-500">
                    暂无传感器数据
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

function InfoBox({ label, value, sub }: { label: string; value: string; sub: string }) {
  return (
    <div className="rounded-xl border border-slate-800 bg-slate-900/70 p-3.5">
      <div className="text-[11px] text-slate-400">{label}</div>
      <div className="mt-1 truncate text-sm font-semibold text-slate-100" title={value}>
        {value}
      </div>
      <div className="mt-0.5 truncate text-[11px] text-slate-500" title={sub}>
        {sub}
      </div>
    </div>
  );
}
