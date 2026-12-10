import { useEffect, useState } from "react";
import { Copy, FileClock, Link2, Plus, ShieldCheck, Trash2, Users } from "lucide-react";
import { api } from "../api";
import type { AuditLogItem, ShareTokenItem, Site, UserItem } from "../types";

type AdminTab = "users" | "shares" | "audit";

export function AdminPage() {
  const [tab, setTab] = useState<AdminTab>("users");
  const [users, setUsers] = useState<UserItem[]>([]);
  const [tokens, setTokens] = useState<ShareTokenItem[]>([]);
  const [logs, setLogs] = useState<AuditLogItem[]>([]);
  const [sites, setSites] = useState<Site[]>([]);
  const [msg, setMsg] = useState<{ type: "ok" | "err"; text: string } | null>(null);

  // 新建用户
  const [newUser, setNewUser] = useState("");
  const [newPass, setNewPass] = useState("");
  const [newRole, setNewRole] = useState<"admin" | "operator" | "viewer">("operator");

  // 新建只读大屏分享链接
  const [shareName, setShareName] = useState("");
  const [shareSiteId, setShareSiteId] = useState("");
  const [shareDays, setShareDays] = useState(30);
  const [justCreatedURL, setJustCreatedURL] = useState("");

  const load = async () => {
    const [u, t, l, st] = await Promise.all([
      api.listUsers(),
      api.listShareTokens(),
      api.listAuditLogs(100),
      api.listSites(),
    ]);
    setUsers(u.users);
    setTokens(t.tokens);
    setLogs(l.logs);
    setSites(st.sites);
  };

  useEffect(() => {
    void load();
  }, []);

  const handleCreateUser = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      await api.createUser({ username: newUser, password: newPass, role: newRole });
      setNewUser("");
      setNewPass("");
      setMsg({ type: "ok", text: "用户创建成功（Argon2id 加盐哈希存储）" });
      await load();
    } catch (err) {
      setMsg({ type: "err", text: err instanceof Error ? err.message : "创建用户失败" });
    }
  };

  const handleCreateShare = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      const res = await api.createShareToken({
        name: shareName,
        site_id: shareSiteId || null,
        expires_days: Number(shareDays),
      });
      const url = `${window.location.origin}/?share_token=${encodeURIComponent(res.raw_token)}`;
      setJustCreatedURL(url);
      setShareName("");
      setMsg({ type: "ok", text: "只读分享链接已生成（明文令牌仅显示这一次，请立即复制）" });
      await load();
    } catch (err) {
      setMsg({ type: "err", text: err instanceof Error ? err.message : "创建分享链接失败" });
    }
  };

  return (
    <div className="space-y-6">
      <div>
        <h2 className="flex items-center gap-2 text-sm font-semibold text-slate-100">
          <ShieldCheck className="h-4 w-4 text-sky-400" />
          安全与权限管理（Admin）
        </h2>
        <p className="text-xs text-slate-400">管理本地 RBAC 账号、可控过期与作用域的只读大屏分享链接，以及全量操作审计日志</p>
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

      <div className="flex gap-2 border-b border-slate-800 pb-2">
        <AdminSubTab active={tab === "users"} onClick={() => setTab("users")} icon={<Users className="h-3.5 w-3.5" />} label={`用户与 RBAC (${users.length})`} />
        <AdminSubTab active={tab === "shares"} onClick={() => setTab("shares")} icon={<Link2 className="h-3.5 w-3.5" />} label={`只读分享链接 (${tokens.length})`} />
        <AdminSubTab active={tab === "audit"} onClick={() => setTab("audit")} icon={<FileClock className="h-3.5 w-3.5" />} label={`操作审计日志 (${logs.length})`} />
      </div>

      {tab === "users" && (
        <div className="space-y-4">
          <form onSubmit={handleCreateUser} className="grid grid-cols-2 gap-3 rounded-xl border border-slate-800 bg-slate-900/70 p-4 md:grid-cols-4">
            <input required placeholder="用户名" value={newUser} onChange={(e) => setNewUser(e.target.value)} className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-2.5 text-xs text-slate-100" />
            <input required type="password" minLength={6} placeholder="初始密码（≥6位）" value={newPass} onChange={(e) => setNewPass(e.target.value)} className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-2.5 text-xs text-slate-100" />
            <select value={newRole} onChange={(e) => setNewRole(e.target.value as UserItem["role"])} className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-2.5 text-xs text-slate-100">
              <option value="viewer">viewer（只读）</option>
              <option value="operator">operator（运维读写）</option>
              <option value="admin">admin（系统管理员）</option>
            </select>
            <button type="submit" className="inline-flex h-8 items-center justify-center gap-1 rounded-lg bg-sky-600 px-3 text-xs font-medium text-white hover:bg-sky-500">
              <Plus className="h-3.5 w-3.5" />
              创建用户
            </button>
          </form>

          <div className="rounded-xl border border-slate-800 bg-slate-900/70 overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead className="border-b border-slate-800 bg-slate-950/60 text-slate-400">
                <tr>
                  <th className="px-4 py-2.5 font-medium">用户名</th>
                  <th className="px-4 py-2.5 font-medium">角色</th>
                  <th className="px-4 py-2.5 font-medium">状态</th>
                  <th className="px-4 py-2.5 font-medium">创建时间</th>
                  <th className="px-4 py-2.5 text-right font-medium">操作</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-800/70">
                {users.map((u) => (
                  <tr key={u.id}>
                    <td className="px-4 py-2.5 font-mono text-slate-100">{u.username}</td>
                    <td className="px-4 py-2.5 font-mono text-sky-300">{u.role}</td>
                    <td className="px-4 py-2.5">
                      <span className={u.enabled ? "text-emerald-400" : "text-slate-500"}>{u.enabled ? "正常" : "已禁用"}</span>
                    </td>
                    <td className="px-4 py-2.5 font-mono text-[11px] text-slate-400">
                      {new Date(u.created_at).toLocaleString("zh-CN")}
                    </td>
                    <td className="px-4 py-2.5 text-right">
                      <div className="inline-flex gap-2">
                        <button
                          onClick={async () => {
                            await api.updateUser(u.id, { role: u.role, enabled: !u.enabled, password: "" });
                            await load();
                          }}
                          className="rounded border border-slate-700 px-2 py-0.5 text-[11px] text-slate-300 hover:bg-slate-800"
                        >
                          {u.enabled ? "禁用" : "启用"}
                        </button>
                        <button
                          onClick={async () => {
                            try {
                              await api.deleteUser(u.id);
                              await load();
                            } catch (err) {
                              setMsg({ type: "err", text: err instanceof Error ? err.message : "删除失败" });
                            }
                          }}
                          className="rounded border border-rose-500/40 p-1 text-rose-300 hover:bg-rose-500/15"
                        >
                          <Trash2 className="h-3 w-3" />
                        </button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      )}

      {tab === "shares" && (
        <div className="space-y-4">
          <form onSubmit={handleCreateShare} className="grid grid-cols-2 gap-3 rounded-xl border border-slate-800 bg-slate-900/70 p-4 md:grid-cols-4">
            <input required placeholder="分享用途（如 值班大屏 / 给研发查看）" value={shareName} onChange={(e) => setShareName(e.target.value)} className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-2.5 text-xs text-slate-100" />
            <select value={shareSiteId} onChange={(e) => setShareSiteId(e.target.value)} className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-2.5 text-xs text-slate-100">
              <option value="">全部机房（全局只读）</option>
              {sites.map((s) => (
                <option key={s.id} value={s.id}>
                  仅限机房：{s.name}
                </option>
              ))}
            </select>
            <select value={shareDays} onChange={(e) => setShareDays(Number(e.target.value))} className="h-8 rounded-lg border border-slate-700 bg-slate-950 px-2.5 text-xs text-slate-100">
              <option value={7}>7 天有效</option>
              <option value={30}>30 天有效</option>
              <option value={90}>90 天有效</option>
              <option value={0}>长期有效（可随时吊销）</option>
            </select>
            <button type="submit" className="inline-flex h-8 items-center justify-center gap-1 rounded-lg bg-sky-600 px-3 text-xs font-medium text-white hover:bg-sky-500">
              <Link2 className="h-3.5 w-3.5" />
              生成只读链接
            </button>
          </form>

          {justCreatedURL && (
            <div className="flex items-center justify-between gap-3 rounded-xl border border-emerald-500/40 bg-emerald-950/25 p-4 text-xs">
              <div className="min-w-0">
                <div className="font-semibold text-emerald-300">只读大屏链接已生成（请立即复制，刷新后不再显示）：</div>
                <div className="mt-1 truncate font-mono text-slate-200">{justCreatedURL}</div>
              </div>
              <button
                onClick={() => {
                  void navigator.clipboard.writeText(justCreatedURL);
                  setMsg({ type: "ok", text: "分享链接已复制到剪贴板" });
                }}
                className="inline-flex shrink-0 items-center gap-1 rounded-lg bg-emerald-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-emerald-500"
              >
                <Copy className="h-3.5 w-3.5" />
                复制
              </button>
            </div>
          )}

          <div className="rounded-xl border border-slate-800 bg-slate-900/70 overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead className="border-b border-slate-800 bg-slate-950/60 text-slate-400">
                <tr>
                  <th className="px-4 py-2.5 font-medium">名称</th>
                  <th className="px-4 py-2.5 font-medium">机房作用域</th>
                  <th className="px-4 py-2.5 font-medium">过期时间</th>
                  <th className="px-4 py-2.5 font-medium">创建人</th>
                  <th className="px-4 py-2.5 text-right font-medium">操作</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-800/70">
                {tokens.map((t) => (
                  <tr key={t.id}>
                    <td className="px-4 py-2.5 font-medium text-slate-100">{t.name}</td>
                    <td className="px-4 py-2.5 text-sky-300">{t.site_name || "全部机房"}</td>
                    <td className="px-4 py-2.5 font-mono text-[11px] text-slate-400">
                      {t.expires_at ? new Date(t.expires_at).toLocaleString("zh-CN") : "永不过期"}
                    </td>
                    <td className="px-4 py-2.5 text-slate-400">{t.created_by}</td>
                    <td className="px-4 py-2.5 text-right">
                      <button
                        onClick={async () => {
                          await api.deleteShareToken(t.id);
                          await load();
                        }}
                        className="rounded border border-rose-500/40 px-2 py-0.5 text-[11px] text-rose-300 hover:bg-rose-500/15"
                      >
                        吊销
                      </button>
                    </td>
                  </tr>
                ))}
                {tokens.length === 0 && (
                  <tr>
                    <td colSpan={5} className="px-4 py-8 text-center text-slate-500">
                      暂无活跃的只读分享链接
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
        </div>
      )}

      {tab === "audit" && (
        <div className="rounded-xl border border-slate-800 bg-slate-900/70 overflow-x-auto">
          <table className="w-full text-left text-xs">
            <thead className="border-b border-slate-800 bg-slate-950/60 text-slate-400">
              <tr>
                <th className="px-4 py-2.5 font-medium">时间</th>
                <th className="px-4 py-2.5 font-medium">操作人</th>
                <th className="px-4 py-2.5 font-medium">动作</th>
                <th className="px-4 py-2.5 font-medium">目标</th>
                <th className="px-4 py-2.5 font-medium">详情</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-800/70">
              {logs.map((l) => (
                <tr key={l.id}>
                  <td className="whitespace-nowrap px-4 py-2.5 font-mono text-[11px] text-slate-400">
                    {new Date(l.created_at).toLocaleString("zh-CN")}
                  </td>
                  <td className="px-4 py-2.5 font-mono text-sky-300">{l.actor}</td>
                  <td className="px-4 py-2.5 font-mono text-slate-200">{l.action}</td>
                  <td className="px-4 py-2.5 font-mono text-slate-300">{l.target}</td>
                  <td className="px-4 py-2.5 font-mono text-[11px] text-slate-500">{JSON.stringify(l.detail)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}

function AdminSubTab({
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
