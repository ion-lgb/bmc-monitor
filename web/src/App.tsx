import { useEffect, useState } from "react";
import { Bell, Eye, LayoutDashboard, LogOut, Radio, Server, ServerCog, ShieldCheck } from "lucide-react";
import { api, getShareToken, setShareToken } from "./api";
import type { AuthMe, Site } from "./types";
import { LoginPage } from "./pages/LoginPage";
import { OverviewPage } from "./pages/OverviewPage";
import { RackViewPage } from "./pages/RackViewPage";
import { ServerDetailPage } from "./pages/ServerDetailPage";
import { ServersPage } from "./pages/ServersPage";
import { CollectorsPage } from "./pages/CollectorsPage";
import { AlertsPage } from "./pages/AlertsPage";
import { AdminPage } from "./pages/AdminPage";

type Tab = "overview" | "racks" | "alerts" | "servers" | "collectors" | "admin";
const RANGES = ["15m", "1h", "6h", "24h", "7d", "30d"];

function detectShareTokenFromURL(): string {
  const params = new URLSearchParams(window.location.search);
  const q = params.get("share_token") || params.get("share");
  if (q) return q;
  const m = window.location.pathname.match(/^\/share\/([^/]+)/);
  return m ? decodeURIComponent(m[1]) : "";
}

export default function App() {
  const [me, setMe] = useState<AuthMe | null>(null);
  const [authError, setAuthError] = useState("");
  const [tab, setTab] = useState<Tab>("overview");
  const [selectedServerId, setSelectedServerId] = useState<string | null>(null);
  const [sites, setSites] = useState<Site[]>([]);
  const [siteId, setSiteId] = useState<string>("");
  const [range, setRange] = useState<string>("1h");
  const [firingCount, setFiringCount] = useState<number>(0);
  const [toast, setToast] = useState<string>("");

  const bootstrapAuth = async () => {
    setAuthError("");
    const tok = detectShareTokenFromURL();
    if (tok) setShareToken(tok);
    try {
      const info = await api.me();
      setMe(info);
      if (info.authenticated && info.scoped_site_id) {
        setSiteId(info.scoped_site_id);
      }
    } catch (e) {
      setAuthError(e instanceof Error ? e.message : "鉴权失败");
      setMe({ authenticated: false });
    }
  };

  useEffect(() => {
    void bootstrapAuth();
  }, []);

  const loadSitesAndAlerts = () => {
    if (!me?.authenticated) return;
    api
      .listSites()
      .then((res) => setSites(res.sites))
      .catch(() => {});
    api
      .listAlertEvents("firing", siteId || undefined)
      .then((res) => setFiringCount(res.events.length))
      .catch(() => {});
  };

  useEffect(() => {
    loadSitesAndAlerts();
  }, [me?.authenticated, siteId]);

  // 订阅实时告警 SSE 推送
  useEffect(() => {
    if (!me?.authenticated) return;
    const shareTok = getShareToken();
    const url = shareTok
      ? `/api/v1/events/stream?share_token=${encodeURIComponent(shareTok)}`
      : "/api/v1/events/stream";
    const es = new EventSource(url);
    es.addEventListener("alert", (ev) => {
      try {
        const parsed = JSON.parse((ev as MessageEvent).data);
        const label = parsed.type === "alert_resolved" ? "✅ 告警恢复" : "🚨 告警触发";
        const detail = parsed.payload?.rule_name
          ? `${label}: ${parsed.payload.rule_name} (${parsed.payload.target || ""})`
          : label;
        setToast(detail);
        window.setTimeout(() => setToast(""), 6000);
        loadSitesAndAlerts();
      } catch {
        // ignore malformed event
      }
    });
    return () => es.close();
  }, [me?.authenticated]);

  if (me === null) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-slate-950 text-xs text-slate-400">
        正在检查会话状态...
      </div>
    );
  }

  if (!me.authenticated) {
    return (
      <div>
        {authError && (
          <div className="bg-rose-950/80 py-2 text-center text-xs text-rose-200 border-b border-rose-500/30">
            {authError}
          </div>
        )}
        <LoginPage onSuccess={() => void bootstrapAuth()} />
      </div>
    );
  }

  const isShare = Boolean(me.is_share);
  const isAdmin = me.role === "admin" && !isShare;
  const isOperator = (me.role === "admin" || me.role === "operator") && !isShare;

  const handleLogout = async () => {
    await api.logout().catch(() => {});
    setShareToken("");
    setMe({ authenticated: false });
  };

  const openServer = (id: string) => setSelectedServerId(id);

  return (
    <div className="min-h-screen bg-slate-950 text-slate-100">
      {isShare && (
        <div className="border-b border-sky-500/30 bg-sky-950/50 px-4 py-1.5 text-center text-xs text-sky-200">
          <span className="inline-flex items-center gap-1.5">
            <Eye className="h-3.5 w-3.5" />
            只读大屏分享模式：{me.share_name}
            {me.scoped_site_id ? "（已锁定指定机房作用域）" : "（全局只读）"}
          </span>
        </div>
      )}

      {toast && (
        <div className="fixed bottom-5 right-5 z-50 rounded-xl border border-amber-500/40 bg-slate-900/95 px-4 py-3 text-xs text-amber-200 shadow-2xl">
          {toast}
        </div>
      )}

      {/* 顶栏 */}
      <header className="sticky top-0 z-20 border-b border-slate-800 bg-slate-950/90 backdrop-blur">
        <div className="mx-auto flex max-w-7xl flex-wrap items-center justify-between gap-3 px-4 py-3">
          <div className="flex items-center gap-5">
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

            <nav className="flex flex-wrap items-center gap-1">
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
                active={tab === "alerts" && !selectedServerId}
                onClick={() => {
                  setSelectedServerId(null);
                  setTab("alerts");
                }}
                icon={<Bell className="h-3.5 w-3.5" />}
                label="告警中心"
                badge={firingCount > 0 ? firingCount : undefined}
              />
              {isOperator && (
                <NavBtn
                  active={tab === "servers" && !selectedServerId}
                  onClick={() => {
                    setSelectedServerId(null);
                    setTab("servers");
                  }}
                  icon={<Server className="h-3.5 w-3.5" />}
                  label="服务器管理"
                />
              )}
              {!isShare && (
                <NavBtn
                  active={tab === "collectors" && !selectedServerId}
                  onClick={() => {
                    setSelectedServerId(null);
                    setTab("collectors");
                  }}
                  icon={<Radio className="h-3.5 w-3.5" />}
                  label="采集器状态"
                />
              )}
              {isAdmin && (
                <NavBtn
                  active={tab === "admin" && !selectedServerId}
                  onClick={() => {
                    setSelectedServerId(null);
                    setTab("admin");
                  }}
                  icon={<ShieldCheck className="h-3.5 w-3.5" />}
                  label="安全与权限"
                />
              )}
            </nav>
          </div>

          <div className="flex items-center gap-2">
            {!me.scoped_site_id && (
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
            )}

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

            {!isShare && (
              <div className="ml-1 flex items-center gap-2 border-l border-slate-800 pl-2.5 text-xs">
                <span className="font-mono text-slate-300">{me.username}</span>
                <span className="rounded bg-slate-800 px-1.5 py-0.5 font-mono text-[10px] text-sky-300">
                  {me.role}
                </span>
                <button
                  onClick={() => void handleLogout()}
                  title="退出登录"
                  className="rounded-lg border border-slate-800 p-1.5 text-slate-400 hover:bg-slate-900 hover:text-rose-300"
                >
                  <LogOut className="h-3.5 w-3.5" />
                </button>
              </div>
            )}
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
            onTopologyChanged={loadSitesAndAlerts}
          />
        ) : tab === "alerts" ? (
          <AlertsPage me={me} siteId={siteId} onSelectServer={openServer} />
        ) : tab === "servers" && isOperator ? (
          <ServersPage onSelectServer={openServer} />
        ) : tab === "collectors" && !isShare ? (
          <CollectorsPage />
        ) : tab === "admin" && isAdmin ? (
          <AdminPage />
        ) : (
          <OverviewPage siteId={siteId} range={range} onSelectServer={openServer} />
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
  badge,
}: {
  active: boolean;
  onClick: () => void;
  icon: React.ReactNode;
  label: string;
  badge?: number;
}) {
  return (
    <button
      onClick={onClick}
      className={`inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-xs font-medium transition ${
        active
          ? "bg-slate-800 text-sky-300"
          : "text-slate-400 hover:bg-slate-900 hover:text-slate-200"
      }`}
    >
      {icon}
      {label}
      {badge !== undefined && (
        <span className="rounded-full bg-rose-500 px-1.5 py-0.2 text-[10px] font-bold text-white">{badge}</span>
      )}
    </button>
  );
}
