import { useEffect, useState } from "react";
import { Building2, Plus, RefreshCw, Server, Thermometer, Zap } from "lucide-react";
import { api } from "../api";
import type { RackView, Site } from "../types";
import { fmtNum, StatusBadge } from "../components/StatusBadge";

interface Props {
  siteId: string;
  onSelectServer: (id: string) => void;
  onTopologyChanged: () => void;
}

export function RackViewPage({ siteId, onSelectServer, onTopologyChanged }: Props) {
  const [racks, setRacks] = useState<RackView[]>([]);
  const [sites, setSites] = useState<Site[]>([]);
  const [showAddRack, setShowAddRack] = useState(false);
  const [showAddSite, setShowAddSite] = useState(false);

  // 新建机柜表单
  const [rackSiteId, setRackSiteId] = useState("");
  const [rackName, setRackName] = useState("");
  const [totalU, setTotalU] = useState(42);
  const [powerBudget, setPowerBudget] = useState(8000);

  // 新建机房表单
  const [siteName, setSiteName] = useState("");
  const [siteRegion, setSiteRegion] = useState("");
  const [sitePrice, setSitePrice] = useState(0.85);
  const [siteCarbon, setSiteCarbon] = useState(0.58);

  const [msg, setMsg] = useState<string>("");

  const load = async () => {
    const [rv, st] = await Promise.all([api.listRackViews(siteId || undefined), api.listSites()]);
    setRacks(rv.racks);
    setSites(st.sites);
    if (!rackSiteId && st.sites.length > 0) {
      setRackSiteId(siteId || st.sites[0].id);
    }
  };

  useEffect(() => {
    void load();
    const timer = window.setInterval(() => void load(), 15000);
    return () => window.clearInterval(timer);
  }, [siteId]);

  const handleCreateRack = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      await api.createRack({
        site_id: rackSiteId,
        name: rackName,
        total_u: Number(totalU),
        power_budget_watts: Number(powerBudget),
      });
      setRackName("");
      setShowAddRack(false);
      setMsg("机柜创建成功");
      await load();
    } catch (err) {
      setMsg(err instanceof Error ? err.message : "创建机柜失败");
    }
  };

  const handleCreateSite = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      await api.createSite({
        name: siteName,
        region: siteRegion,
        electricity_price_kwh: Number(sitePrice),
        carbon_factor_kg_kwh: Number(siteCarbon),
      });
      setSiteName("");
      setSiteRegion("");
      setShowAddSite(false);
      setMsg("机房创建成功");
      onTopologyChanged();
      await load();
    } catch (err) {
      setMsg(err instanceof Error ? err.message : "创建机房失败");
    }
  };

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-sm font-semibold text-slate-100">DCIM 机柜视图与功耗热力</h2>
          <p className="text-xs text-slate-400">按机柜 U 位从上到下可视化展示设备状态、功耗预算占比与温度热点</p>
        </div>
        <div className="flex items-center gap-2">
          <button
            onClick={() => {
              setShowAddSite((v) => !v);
              setShowAddRack(false);
            }}
            className="inline-flex items-center gap-1.5 rounded-lg border border-slate-700 bg-slate-900 px-3 py-1.5 text-xs text-slate-200 hover:bg-slate-800"
          >
            <Building2 className="h-3.5 w-3.5 text-sky-400" />
            新建机房
          </button>
          <button
            onClick={() => {
              setShowAddRack((v) => !v);
              setShowAddSite(false);
            }}
            className="inline-flex items-center gap-1.5 rounded-lg bg-sky-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-sky-500"
          >
            <Plus className="h-3.5 w-3.5" />
            新建机柜
          </button>
          <button
            onClick={() => void load()}
            className="inline-flex items-center gap-1.5 rounded-lg border border-slate-700 bg-slate-900 px-2.5 py-1.5 text-xs text-slate-300 hover:bg-slate-800"
          >
            <RefreshCw className="h-3.5 w-3.5" />
          </button>
        </div>
      </div>

      {msg && (
        <div className="rounded-lg border border-sky-500/40 bg-sky-500/10 px-4 py-2 text-xs text-sky-200">{msg}</div>
      )}

      {showAddSite && (
        <form
          onSubmit={handleCreateSite}
          className="grid grid-cols-2 gap-3 rounded-xl border border-slate-800 bg-slate-900/80 p-4 md:grid-cols-5"
        >
          <input
            required
            placeholder="机房名称（如 北京亦庄 IDC）"
            value={siteName}
            onChange={(e) => setSiteName(e.target.value)}
            className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-3 text-xs text-slate-100"
          />
          <input
            placeholder="地域（如 cn-north）"
            value={siteRegion}
            onChange={(e) => setSiteRegion(e.target.value)}
            className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-3 text-xs text-slate-100"
          />
          <input
            type="number"
            step="0.01"
            placeholder="电价 (元/kWh)"
            value={sitePrice}
            onChange={(e) => setSitePrice(Number(e.target.value))}
            className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-3 text-xs text-slate-100"
          />
          <input
            type="number"
            step="0.01"
            placeholder="碳排系数 (kg/kWh)"
            value={siteCarbon}
            onChange={(e) => setSiteCarbon(Number(e.target.value))}
            className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-3 text-xs text-slate-100"
          />
          <button
            type="submit"
            className="h-8 rounded-lg bg-sky-600 px-3 text-xs font-medium text-white hover:bg-sky-500"
          >
            确认创建机房
          </button>
        </form>
      )}

      {showAddRack && (
        <form
          onSubmit={handleCreateRack}
          className="grid grid-cols-2 gap-3 rounded-xl border border-slate-800 bg-slate-900/80 p-4 md:grid-cols-5"
        >
          <select
            value={rackSiteId}
            onChange={(e) => setRackSiteId(e.target.value)}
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
            placeholder="机柜编号（如 A02）"
            value={rackName}
            onChange={(e) => setRackName(e.target.value)}
            className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-3 text-xs text-slate-100"
          />
          <input
            type="number"
            min={1}
            max={60}
            value={totalU}
            onChange={(e) => setTotalU(Number(e.target.value))}
            placeholder="总 U 数"
            className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-3 text-xs text-slate-100"
          />
          <input
            type="number"
            min={500}
            step={500}
            value={powerBudget}
            onChange={(e) => setPowerBudget(Number(e.target.value))}
            placeholder="功耗预算 (W)"
            className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-3 text-xs text-slate-100"
          />
          <button
            type="submit"
            className="h-8 rounded-lg bg-sky-600 px-3 text-xs font-medium text-white hover:bg-sky-500"
          >
            确认创建机柜
          </button>
        </form>
      )}

      {/* 机柜卡片网格 */}
      <div className="grid grid-cols-1 gap-5 lg:grid-cols-2 xl:grid-cols-3">
        {racks.map((rack) => {
          const pct = Math.min(100, rack.power_util_pct);
          const barColor =
            rack.power_util_pct >= 85
              ? "bg-rose-500"
              : rack.power_util_pct >= 70
                ? "bg-amber-400"
                : "bg-sky-400";

          return (
            <div key={rack.id} className="flex flex-col rounded-xl border border-slate-800 bg-slate-900/70">
              {/* 机柜头部 */}
              <div className="border-b border-slate-800 p-4">
                <div className="flex items-center justify-between">
                  <div>
                    <div className="flex items-center gap-2">
                      <span className="font-mono text-base font-bold text-slate-100">{rack.name}</span>
                      <span className="rounded bg-slate-800 px-1.5 py-0.5 font-mono text-[11px] text-slate-400">
                        {rack.total_u}U
                      </span>
                    </div>
                    <div className="text-xs text-slate-500">{rack.site_name}</div>
                  </div>
                  <div className="text-right text-xs">
                    <div className="text-slate-300">{rack.server_count} 台设备</div>
                    <div className="text-[11px] text-slate-500">
                      在线 {rack.online_count} · 异常 {rack.partial_count} · 失联 {rack.down_count}
                    </div>
                  </div>
                </div>

                {/* 功耗预算进度条 */}
                <div className="mt-3 space-y-1">
                  <div className="flex items-center justify-between text-xs">
                    <span className="inline-flex items-center gap-1 text-slate-400">
                      <Zap className="h-3.5 w-3.5 text-amber-400" />
                      {rack.total_power_watts.toFixed(0)} W / {rack.power_budget_watts.toFixed(0)} W
                    </span>
                    <span className="font-mono text-slate-200">{rack.power_util_pct.toFixed(1)}%</span>
                  </div>
                  <div className="h-2 w-full overflow-hidden rounded-full bg-slate-800">
                    <div className={`h-full rounded-full transition-all ${barColor}`} style={{ width: `${pct}%` }} />
                  </div>
                </div>

                <div className="mt-2.5 flex items-center justify-between text-[11px] text-slate-400">
                  <span className="inline-flex items-center gap-1">
                    <Thermometer className="h-3.5 w-3.5 text-cyan-400" />
                    进风最低 {fmtNum(rack.min_inlet_temp_c, 1, "°C")}
                  </span>
                  <span>CPU 热点 {fmtNum(rack.max_cpu_temp_c, 1, "°C")}</span>
                </div>
              </div>

              {/* 机柜物理槽位列表 */}
              <div className="flex-1 space-y-2 p-3">
                {rack.servers.map((srv) => {
                  const st = srv.live?.status || "unknown";
                  const borderTone =
                    st === "down"
                      ? "border-rose-500/40 bg-rose-950/20"
                      : st === "partial"
                        ? "border-amber-500/40 bg-amber-950/15"
                        : "border-slate-800 bg-slate-950/70";
                  return (
                    <button
                      key={srv.id}
                      onClick={() => onSelectServer(srv.id)}
                      className={`flex w-full items-center justify-between rounded-lg border px-3 py-2 text-left transition hover:border-sky-500/50 ${borderTone}`}
                    >
                      <div className="flex items-center gap-2.5 min-w-0">
                        <span className="w-9 shrink-0 rounded bg-slate-900 py-1 text-center font-mono text-[11px] font-semibold text-slate-400 border border-slate-800">
                          {srv.u_pos ? `U${srv.u_pos}` : "—"}
                        </span>
                        <div className="min-w-0">
                          <div className="flex items-center gap-2">
                            <span className="truncate font-mono text-xs font-medium text-sky-300">{srv.bmc_ip}</span>
                            <StatusBadge status={st} />
                          </div>
                          <div className="truncate text-[11px] text-slate-400">
                            {srv.hostname || "未命名"} · {srv.asset?.model || srv.protocol_mode}
                          </div>
                        </div>
                      </div>
                      <div className="shrink-0 text-right font-mono text-[11px]">
                        <div className="text-slate-200">{fmtNum(srv.live?.total_power_watts, 0, "W")}</div>
                        <div className="text-slate-500">CPU {fmtNum(srv.live?.max_cpu_temp_c, 0, "°C")}</div>
                      </div>
                    </button>
                  );
                })}
                {rack.servers.length === 0 && (
                  <div className="flex flex-col items-center justify-center py-8 text-xs text-slate-500">
                    <Server className="mb-1.5 h-5 w-5 opacity-40" />
                    该机柜暂未挂载服务器
                  </div>
                )}
              </div>
            </div>
          );
        })}
      </div>
    </div>
  );
}
