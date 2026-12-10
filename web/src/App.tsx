import { useEffect, useState } from "react";
import { LayoutDashboard, Radio, Server, ServerCog } from "lucide-react";
import { api } from "./api";
import type { Site } from "./types";
import { OverviewPage } from "./pages/OverviewPage";
import { RackViewPage } from "./pages/RackViewPage";
import { ServerDetailPage } from "./pages/ServerDetailPage";
import { ServersPage } from "./pages/ServersPage";
import { CollectorsPage } from "./pages/CollectorsPage";

type Tab = "overview" | "racks" | "servers" | "collectors";
const RANGES = ["15m", "1h", "6h", "24h", "7d", "30d"];

export default function App() {
  const [tab, setTab] = useState<Tab>("overview");
  const [selectedServerId, setSelectedServerId] = useState<string | null>(null);
  const [sites, setSites] = useState<Site[]>([]);
  const [siteId, setSiteId] = useState<string>("");
  const [range, setRange] = useState<string>("1h");

  const loadSites = () => {
    api
      .listSites()
      .then((res) => setSites(res.sites))
      .catch(() => {});
  };

  useEffect(() => {
    loadSites();
  }, []);

  const openServer = (id: string) => {
    setSelectedServerId(id);
  };

  return (
    <div className="min-h-screen bg-slate-950 text-slate-100">
      {/* 顶栏 */}
      <header className="sticky top-0 z-20 border-b border-slate-800 bg-slate-950/90 backdrop-blur">
        <div className="mx-auto flex max-w-7xl flex-wrap items-center justify-between gap-3 px-4 py-3">
          <div className="flex items-center gap-6">
            <button
              onClick={() => {
                setSelectedServerId(null);
                setTab("overview");
              }}
              className="flex items-center gap-2 text-left"
            >
              <span className="flex h-7 w-7 items-center justify-center rounded-lg border border-sky-500/30 bg-sky-500/20 font-mono text-xs font-bold text-sky-400">
                BM
              </span>
              <div>
                <div className="text-sm font-semibold leading-tight text-slate-100">BMC Monitor v2</div>
                <div className="text-[10px] text-slate-500">企业级带外硬件监控 · Redfish / IPMI / DCIM</div>
              </div>
            </button>

            <nav className="flex items-center gap-1">
              <NavBtn
                active={tab === "overview" && !selectedServerId}
                onClick={() => {
                  setSelectedServerId(null);
                  setTab("overview");
                }}
                icon={<LayoutDashboard className="h-3.5 w-3.5" />}
                label="机房总览"
              />
              <NavBtn
                active={tab === "racks" && !selectedServerId}
                onClick={() => {
                  setSelectedServerId(null);
                  setTab("racks");
                }}
                icon={<ServerCog className="h-3.5 w-3.5" />}
                label="机柜视图"
              />
              <NavBtn
                active={tab === "servers" && !selectedServerId}
                onClick={() => {
                  setSelectedServerId(null);
                  setTab("servers");
                }}
                icon={<Server className="h-3.5 w-3.5" />}
                label="服务器管理"
              />
              <NavBtn
                active={tab === "collectors" && !selectedServerId}
                onClick={() => {
                  setSelectedServerId(null);
                  setTab("collectors");
                }}
                icon={<Radio className="h-3.5 w-3.5" />}
                label="采集器状态"
              />
            </nav>
          </div>

          <div className="flex items-center gap-2">
            <select
              value={siteId}
              onChange={(e) => setSiteId(e.target.value)}
              className="h-8 rounded-lg border border-slate-700 bg-slate-900 px-2.5 text-xs text-slate-200 focus:border-sky-500 focus:outline-none"
            >
              <option value="">全部机房</option>
              {sites.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
            </select>

            <div className="flex rounded-lg border border-slate-800 bg-slate-900 p-0.5">
              {RANGES.map((r) => (
                <button
                  key={r}
                  onClick={() => setRange(r)}
                  className={`rounded-md px-2 py-1 text-xs font-medium ${
                    range === r ? "bg-sky-600 text-white" : "text-slate-400 hover:text-slate-200"
                  }`}
                >
                  {r}
                </button>
              ))}
            </div>
          </div>
        </div>
      </header>

      {/* 主内容 */}
      <main className="mx-auto max-w-7xl px-4 py-6">
        {selectedServerId ? (
          <ServerDetailPage
            serverId={selectedServerId}
            range={range}
            onBack={() => setSelectedServerId(null)}
          />
        ) : tab === "overview" ? (
          <OverviewPage siteId={siteId} range={range} onSelectServer={openServer} />
        ) : tab === "racks" ? (
          <RackViewPage
            siteId={siteId}
            onSelectServer={openServer}
            onTopologyChanged={loadSites}
          />
        ) : tab === "servers" ? (
          <ServersPage onSelectServer={openServer} />
        ) : (
          <CollectorsPage />
        )}
      </main>
    </div>
  );
}

function NavBtn({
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
        active
          ? "bg-slate-800 text-sky-300"
          : "text-slate-400 hover:bg-slate-900 hover:text-slate-200"
      }`}
    >
      {icon}
      {label}
    </button>
  );
}
