import { useEffect, useState } from "react";
import { Plus, Radio, RefreshCw } from "lucide-react";
import { api } from "../api";
import type { CollectorHeartbeat, Site, Zone } from "../types";
import { fmtTimeShort } from "../components/StatusBadge";

export function CollectorsPage() {
  const [collectors, setCollectors] = useState<CollectorHeartbeat[]>([]);
  const [zones, setZones] = useState<Zone[]>([]);
  const [sites, setSites] = useState<Site[]>([]);
  const [showAddZone, setShowAddZone] = useState(false);

  const [zoneSiteId, setZoneSiteId] = useState("");
  const [zoneName, setZoneName] = useState("");
  const [intervalSec, setIntervalSec] = useState(15);
  const [zoneToken, setZoneToken] = useState("");
  const [msg, setMsg] = useState("");

  const load = async () => {
    const [c, z, st] = await Promise.all([api.listCollectors(), api.listZones(), api.listSites()]);
    setCollectors(c.collectors);
    setZones(z.zones);
    setSites(st.sites);
    if (!zoneSiteId && st.sites.length > 0) {
      setZoneSiteId(st.sites[0].id);
    }
  };

  useEffect(() => {
    void load();
    const timer = window.setInterval(() => void load(), 10000);
    return () => window.clearInterval(timer);
  }, []);

  const handleCreateZone = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      await api.createZone({
        site_id: zoneSiteId,
        name: zoneName,
        scrape_interval_sec: Number(intervalSec),
        token: zoneToken,
      });
      setZoneName("");
      setZoneToken("");
      setShowAddZone(false);
      setMsg("采集 Zone 创建成功，可使用对应 COLLECTOR_ZONE 与 ZONE_TOKEN 部署采集器");
      await load();
    } catch (err) {
      setMsg(err instanceof Error ? err.message : "创建 Zone 失败");
    }
  };

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h2 className="text-sm font-semibold text-slate-100">分布式采集器与 Zone 状态</h2>
          <p className="text-xs text-slate-400">
            基于 NATS KV 心跳（TTL 25s）与 Rendezvous 一致性哈希自动分片；同 Zone 任意节点故障 15s 内自动接管
          </p>
        </div>
        <div className="flex items-center gap-2">
          <button
            onClick={() => setShowAddZone((v) => !v)}
            className="inline-flex items-center gap-1.5 rounded-lg bg-sky-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-sky-500"
          >
            <Plus className="h-3.5 w-3.5" />
            新建 Zone
          </button>
          <button
            onClick={() => void load()}
            className="inline-flex items-center gap-1.5 rounded-lg border border-slate-700 bg-slate-900 px-3 py-1.5 text-xs text-slate-300 hover:bg-slate-800"
          >
            <RefreshCw className="h-3.5 w-3.5" />
            刷新
          </button>
        </div>
      </div>

      {msg && (
        <div className="rounded-lg border border-sky-500/40 bg-sky-500/10 px-4 py-2 text-xs text-sky-200">{msg}</div>
      )}

      {showAddZone && (
        <form
          onSubmit={handleCreateZone}
          className="grid grid-cols-2 gap-3 rounded-xl border border-slate-800 bg-slate-900/80 p-4 md:grid-cols-5"
        >
          <select
            value={zoneSiteId}
            onChange={(e) => setZoneSiteId(e.target.value)}
            className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-2.5 text-xs text-slate-100"
          >
            {sites.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
          </select>
          <input
            required
            placeholder="Zone 名称（如 idc-bj-oob）"
            value={zoneName}
            onChange={(e) => setZoneName(e.target.value)}
            className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-3 text-xs text-slate-100"
          />
          <input
            type="number"
            min={5}
            max={300}
            value={intervalSec}
            onChange={(e) => setIntervalSec(Number(e.target.value))}
            placeholder="采集间隔 (秒)"
            className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-3 text-xs text-slate-100"
          />
          <input
            placeholder="Zone Token（可选，建议高熵串）"
            value={zoneToken}
            onChange={(e) => setZoneToken(e.target.value)}
            className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-3 text-xs text-slate-100"
          />
          <button
            type="submit"
            className="h-8 rounded-lg bg-sky-600 px-3 text-xs font-medium text-white hover:bg-sky-500"
          >
            确认创建 Zone
          </button>
        </form>
      )}

      <div className="grid grid-cols-1 gap-4 md:grid-cols-3">
        {zones.map((z) => {
          const members = collectors.filter((c) => c.zone === z.name);
          const siteName = sites.find((s) => s.id === z.site_id)?.name || "—";
          return (
            <div key={z.id} className="rounded-xl border border-slate-800 bg-slate-900/70 p-4">
              <div className="flex items-center justify-between">
                <span className="font-mono text-sm font-semibold text-sky-300">{z.name}</span>
                <span
                  className={`rounded-full px-2 py-0.5 text-[11px] font-medium ${
                    members.length > 0
                      ? "bg-emerald-500/15 text-emerald-300"
                      : "bg-rose-500/15 text-rose-300"
                  }`}
                >
                  {members.length} 个在线节点
                </span>
              </div>
              <div className="mt-1 text-xs text-slate-400">
                所属机房：{siteName} · 采集频率：{z.scrape_interval_sec}s
              </div>
            </div>
          );
        })}
      </div>

      <div className="rounded-xl border border-slate-800 bg-slate-900/70">
        <div className="border-b border-slate-800 p-4 text-sm font-semibold text-slate-100">
          在线 Collector 实例 ({collectors.length})
        </div>
        <div className="overflow-x-auto">
          <table className="w-full text-left text-xs">
            <thead className="border-b border-slate-800 bg-slate-950/60 text-slate-400">
              <tr>
                <th className="px-4 py-2.5 font-medium">Collector ID</th>
                <th className="px-4 py-2.5 font-medium">所属 Zone</th>
                <th className="px-4 py-2.5 font-medium">版本</th>
                <th className="px-4 py-2.5 text-right font-medium">当前分片负载</th>
                <th className="px-4 py-2.5 text-right font-medium">最近心跳</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-800/70">
              {collectors.map((c) => (
                <tr key={`${c.zone}-${c.collector_id}`}>
                  <td className="px-4 py-3 font-mono text-slate-200">
                    <span className="inline-flex items-center gap-2">
                      <Radio className="h-3.5 w-3.5 text-emerald-400" />
                      {c.collector_id}
                    </span>
                  </td>
                  <td className="px-4 py-3 font-mono text-sky-300">{c.zone}</td>
                  <td className="px-4 py-3 text-slate-400">{c.version}</td>
                  <td className="px-4 py-3 text-right font-mono text-slate-200">
                    {c.assigned_count} / {c.total_zone_count} 台
                  </td>
                  <td className="px-4 py-3 text-right font-mono text-slate-400">{fmtTimeShort(c.last_beat_at)}</td>
                </tr>
              ))}
              {collectors.length === 0 && (
                <tr>
                  <td colSpan={5} className="px-4 py-10 text-center text-slate-500">
                    当前没有在线的 bmc-collector 实例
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
