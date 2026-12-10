import { useEffect, useState } from "react";
import { CheckCircle2, Plus, Radar, Trash2, Upload, XCircle } from "lucide-react";
import { api } from "../api";
import type { ProbeResponse, Rack, ServerItem, Zone } from "../types";
import { StatusBadge } from "../components/StatusBadge";

interface Props {
  onSelectServer: (id: string) => void;
}

const ALL_COLLECTORS = ["ipmi", "dcmi", "bmc", "chassis", "sel"];

export function ServersPage({ onSelectServer }: Props) {
  const [servers, setServers] = useState<ServerItem[]>([]);
  const [zones, setZones] = useState<Zone[]>([]);
  const [racks, setRacks] = useState<Rack[]>([]);

  const [editingId, setEditingId] = useState<string | null>(null);
  const [zoneId, setZoneId] = useState("");
  const [rackId, setRackId] = useState("");
  const [uPos, setUPos] = useState<string>("");
  const [hostname, setHostname] = useState("");
  const [bmcIp, setBmcIp] = useState("");
  const [username, setUsername] = useState("admin");
  const [password, setPassword] = useState("");
  const [protocolMode, setProtocolMode] = useState("auto");
  const [ipmiDriver, setIpmiDriver] = useState("LAN_2_0");
  const [ipmiPrivilege, setIpmiPrivilege] = useState("administrator");
  const [authcap, setAuthcap] = useState(true);
  const [collectors, setCollectors] = useState<string[]>(["ipmi", "dcmi", "bmc", "chassis"]);

  // 批量导入状态
  const [showBatch, setShowBatch] = useState(false);
  const [batchText, setBatchText] = useState(
    "# 每行格式: bmc_ip,hostname,username,password,u_pos(可选)\n10.20.0.31,gpu-batch-01,admin,mock-pass,16\n10.20.0.32,gpu-batch-02,admin,mock-pass,18",
  );
  const [batchImporting, setBatchImporting] = useState(false);

  const [probeResult, setProbeResult] = useState<ProbeResponse | null>(null);
  const [probing, setProbing] = useState(false);
  const [saving, setSaving] = useState(false);
  const [message, setMessage] = useState<{ type: "ok" | "err"; text: string } | null>(null);

  const load = async () => {
    const [srvRes, zoneRes, rackRes] = await Promise.all([
      api.listServers(),
      api.listZones(),
      api.listRacks(),
    ]);
    setServers(srvRes.servers);
    setZones(zoneRes.zones);
    setRacks(rackRes.racks);
    if (!zoneId && zoneRes.zones.length > 0) {
      setZoneId(zoneRes.zones[0].id);
    }
    if (!rackId && rackRes.racks.length > 0) {
      setRackId(rackRes.racks[0].id);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const resetForm = () => {
    setEditingId(null);
    setHostname("");
    setBmcIp("");
    setUPos("");
    setUsername("admin");
    setPassword("");
    setProtocolMode("auto");
    setIpmiDriver("LAN_2_0");
    setIpmiPrivilege("administrator");
    setAuthcap(true);
    setCollectors(["ipmi", "dcmi", "bmc", "chassis"]);
    setProbeResult(null);
  };

  const startEdit = (s: ServerItem) => {
    setEditingId(s.id);
    setZoneId(s.zone_id);
    setRackId(s.rack_id || "");
    setUPos(s.u_pos !== null && s.u_pos !== undefined ? String(s.u_pos) : "");
    setHostname(s.hostname);
    setBmcIp(s.bmc_ip);
    setUsername(s.username);
    setPassword("");
    setProtocolMode(s.protocol_mode);
    setIpmiDriver(s.ipmi_driver);
    setIpmiPrivilege(s.ipmi_privilege);
    setAuthcap(s.authcap);
    setCollectors(s.enabled_collectors?.length ? s.enabled_collectors : ["ipmi", "dcmi", "bmc", "chassis"]);
    setProbeResult(null);
    setMessage(null);
  };

  const handleProbe = async () => {
    const z = zones.find((x) => x.id === zoneId);
    setProbing(true);
    setProbeResult(null);
    setMessage(null);
    try {
      const res = await api.probeServer({
        zone: z?.name || "default-zone",
        bmc_ip: bmcIp,
        username,
        password,
        protocol_mode: protocolMode,
        ipmi_driver: ipmiDriver,
        ipmi_privilege: ipmiPrivilege,
        authcap,
        enabled_collectors: collectors,
      });
      setProbeResult(res);
    } catch (e) {
      setMessage({ type: "err", text: e instanceof Error ? e.message : "实时探测失败" });
    } finally {
      setProbing(false);
    }
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setSaving(true);
    setMessage(null);
    try {
      const parsedU = uPos.trim() !== "" ? Number(uPos) : null;
      const payload = {
        zone_id: zoneId,
        rack_id: rackId || null,
        u_pos: Number.isFinite(parsedU) ? parsedU : null,
        hostname,
        bmc_ip: bmcIp,
        username,
        password,
        protocol_mode: protocolMode,
        ipmi_driver: ipmiDriver,
        ipmi_privilege: ipmiPrivilege,
        authcap,
        enabled_collectors: collectors,
        enabled: true,
      };
      if (editingId) {
        await api.updateServer(editingId, payload);
        setMessage({ type: "ok", text: `已更新 ${bmcIp}，对应 Zone 采集器已自动刷新目标清单` });
      } else {
        await api.createServer(payload);
        setMessage({ type: "ok", text: `已添加 ${bmcIp}（凭据已 AES-256-GCM 加密落库），采集器将在数秒内开始抓取` });
      }
      resetForm();
      await load();
    } catch (err) {
      setMessage({ type: "err", text: err instanceof Error ? err.message : "保存失败" });
    } finally {
      setSaving(false);
    }
  };

  const handleBatchImport = async () => {
    setBatchImporting(true);
    setMessage(null);
    try {
      const lines = batchText
        .split("\n")
        .map((l) => l.trim())
        .filter((l) => l && !l.startsWith("#"));
      const items = lines.map((line) => {
        const [ip, host, user, pass, u] = line.split(",").map((x) => x.trim());
        const uNum = u ? Number(u) : null;
        return {
          zone_id: zoneId,
          rack_id: rackId || null,
          u_pos: uNum && Number.isFinite(uNum) ? uNum : null,
          bmc_ip: ip || "",
          hostname: host || "",
          username: user || "admin",
          password: pass || "",
          protocol_mode: protocolMode,
          ipmi_driver: ipmiDriver,
          ipmi_privilege: ipmiPrivilege,
          authcap,
          enabled_collectors: collectors,
          enabled: true,
        };
      });
      const res = await api.batchCreateServers(items);
      if (res.failed === 0) {
        setMessage({ type: "ok", text: `批量导入成功：共纳管 ${res.created} 台服务器` });
        setShowBatch(false);
      } else {
        const firstErr = res.errors?.[0] ? `（首条错误 ${res.errors[0].bmc_ip}: ${res.errors[0].error}）` : "";
        setMessage({ type: "err", text: `批量导入完成：成功 ${res.created} 台，失败 ${res.failed} 台 ${firstErr}` });
      }
      await load();
    } catch (err) {
      setMessage({ type: "err", text: err instanceof Error ? err.message : "批量导入失败" });
    } finally {
      setBatchImporting(false);
    }
  };

  const handleDelete = async (s: ServerItem) => {
    if (!window.confirm(`确定删除 ${s.bmc_ip}（${s.hostname || "未命名"}）？\n将同时停止采集并清空历史时序数据。`)) {
      return;
    }
    try {
      await api.deleteServer(s.id);
      setMessage({ type: "ok", text: `已删除 ${s.bmc_ip} 并清空历史数据` });
      if (editingId === s.id) resetForm();
      await load();
    } catch (err) {
      setMessage({ type: "err", text: err instanceof Error ? err.message : "删除失败" });
    }
  };

  const toggleCollector = (c: string) => {
    setCollectors((prev) => (prev.includes(c) ? prev.filter((x) => x !== c) : [...prev, c]));
  };

  return (
    <div className="grid grid-cols-1 gap-6 lg:grid-cols-12">
      {/* 左侧表单 */}
      <form
        onSubmit={handleSubmit}
        className="space-y-4 rounded-xl border border-slate-800 bg-slate-900/70 p-5 lg:col-span-5"
      >
        <div className="flex items-center justify-between">
          <div>
            <h2 className="text-sm font-semibold text-slate-100">
              {editingId ? `编辑服务器 ${bmcIp}` : "添加服务器"}
            </h2>
            <p className="text-xs text-slate-400">凭据经 AES-256-GCM 加密存储，Collector 仅驻留内存</p>
          </div>
          <div className="flex items-center gap-1.5">
            {!editingId && (
              <button
                type="button"
                onClick={() => setShowBatch((v) => !v)}
                className="inline-flex items-center gap-1 rounded-md border border-slate-700 px-2.5 py-1 text-xs text-slate-300 hover:bg-slate-800"
              >
                <Upload className="h-3 w-3" />
                {showBatch ? "切回单台" : "批量导入"}
              </button>
            )}
            {editingId && (
              <button
                type="button"
                onClick={resetForm}
                className="rounded-md border border-slate-700 px-2.5 py-1 text-xs text-slate-300 hover:bg-slate-800"
              >
                取消编辑
              </button>
            )}
          </div>
        </div>

        {message && (
          <div
            className={`rounded-lg border px-3 py-2 text-xs ${
              message.type === "ok"
                ? "border-emerald-500/40 bg-emerald-500/10 text-emerald-300"
                : "border-rose-500/40 bg-rose-500/10 text-rose-300"
            }`}
          >
            {message.text}
          </div>
        )}

        {showBatch ? (
          <div className="space-y-3">
            <div className="grid grid-cols-3 gap-2">
              <Field label="目标 Zone">
                <select value={zoneId} onChange={(e) => setZoneId(e.target.value)} className="input-box">
                  {zones.map((z) => (
                    <option key={z.id} value={z.id}>
                      {z.name}
                    </option>
                  ))}
                </select>
              </Field>
              <Field label="目标机柜">
                <select value={rackId} onChange={(e) => setRackId(e.target.value)} className="input-box">
                  <option value="">不指定</option>
                  {racks.map((r) => (
                    <option key={r.id} value={r.id}>
                      {r.name}
                    </option>
                  ))}
                </select>
              </Field>
              <Field label="协议模式">
                <select value={protocolMode} onChange={(e) => setProtocolMode(e.target.value)} className="input-box">
                  <option value="auto">Auto (Redfish→IPMI)</option>
                  <option value="redfish">Redfish</option>
                  <option value="ipmi_go">IPMI (go-ipmi)</option>
                  <option value="ipmi_freeipmi">IPMI (freeipmi)</option>
                  <option value="mock">Mock 仿真</option>
                </select>
              </Field>
            </div>
            <Field label="CSV 清单（每行一台：bmc_ip,hostname,username,password,u_pos）">
              <textarea
                rows={7}
                value={batchText}
                onChange={(e) => setBatchText(e.target.value)}
                className="w-full rounded-lg border border-slate-700 bg-slate-950 p-2.5 font-mono text-xs text-slate-200 focus:border-sky-500 focus:outline-none"
              />
            </Field>
            <button
              type="button"
              disabled={batchImporting}
              onClick={() => void handleBatchImport()}
              className="inline-flex items-center gap-1.5 rounded-lg bg-sky-600 px-4 py-2 text-xs font-medium text-white hover:bg-sky-500 disabled:opacity-50"
            >
              <Upload className="h-3.5 w-3.5" />
              {batchImporting ? "正在批量导入..." : "执行批量纳管"}
            </button>
          </div>
        ) : (
          <>
            <div className="grid grid-cols-2 gap-3">
              <Field label="BMC IP 地址 *">
                <input
                  required
                  value={bmcIp}
                  onChange={(e) => setBmcIp(e.target.value)}
                  placeholder="10.20.0.100"
                  className="input-box"
                />
              </Field>
              <Field label="主机名 / 备注">
                <input
                  value={hostname}
                  onChange={(e) => setHostname(e.target.value)}
                  placeholder="gpu-node-09"
                  className="input-box"
                />
              </Field>
              <Field label="采集网段 (Zone) *">
                <select value={zoneId} onChange={(e) => setZoneId(e.target.value)} className="input-box">
                  {zones.map((z) => (
                    <option key={z.id} value={z.id}>
                      {z.name} ({z.scrape_interval_sec}s)
                    </option>
                  ))}
                </select>
              </Field>
              <div className="grid grid-cols-3 gap-2">
                <div className="col-span-2">
                  <Field label="所属机柜">
                    <select value={rackId} onChange={(e) => setRackId(e.target.value)} className="input-box">
                      <option value="">不指定</option>
                      {racks.map((r) => (
                        <option key={r.id} value={r.id}>
                          {r.name}
                        </option>
                      ))}
                    </select>
                  </Field>
                </div>
                <Field label="U 位">
                  <input
                    type="number"
                    min={1}
                    max={60}
                    value={uPos}
                    onChange={(e) => setUPos(e.target.value)}
                    placeholder="12"
                    className="input-box"
                  />
                </Field>
              </div>
              <Field label="BMC 用户名 *">
                <input required value={username} onChange={(e) => setUsername(e.target.value)} className="input-box" />
              </Field>
              <Field label={editingId ? "密码（留空不改）" : "BMC 密码 *"}>
                <input
                  type="password"
                  required={!editingId}
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  placeholder={editingId ? "留空沿用原密码" : "••••••••"}
                  className="input-box"
                />
              </Field>
            </div>

            <div className="grid grid-cols-3 gap-3 border-t border-slate-800 pt-3">
              <Field label="采集协议模式">
                <select value={protocolMode} onChange={(e) => setProtocolMode(e.target.value)} className="input-box">
                  <option value="auto">Auto (Redfish→IPMI)</option>
                  <option value="redfish">Redfish (HTTPS)</option>
                  <option value="ipmi_go">IPMI (纯 Go + 回退)</option>
                  <option value="ipmi_freeipmi">IPMI (freeipmi CLI)</option>
                  <option value="mock">Mock 仿真</option>
                </select>
              </Field>
              <Field label="IPMI Driver">
                <select value={ipmiDriver} onChange={(e) => setIpmiDriver(e.target.value)} className="input-box">
                  <option value="LAN_2_0">LAN_2_0</option>
                  <option value="LAN">LAN (1.5)</option>
                </select>
              </Field>
              <Field label="权限级别">
                <select value={ipmiPrivilege} onChange={(e) => setIpmiPrivilege(e.target.value)} className="input-box">
                  <option value="administrator">administrator</option>
                  <option value="operator">operator</option>
                  <option value="user">user</option>
                </select>
              </Field>
            </div>

            <div className="space-y-2">
              <div className="flex items-center justify-between text-xs text-slate-400">
                <span>启用采集器</span>
                <label className="flex items-center gap-1.5 text-slate-300">
                  <input
                    type="checkbox"
                    checked={authcap}
                    onChange={(e) => setAuthcap(e.target.checked)}
                    className="accent-sky-500"
                  />
                  authcap 兼容模式
                </label>
              </div>
              <div className="flex flex-wrap gap-3">
                {ALL_COLLECTORS.map((c) => (
                  <label key={c} className="flex items-center gap-1.5 text-xs text-slate-300">
                    <input
                      type="checkbox"
                      checked={collectors.includes(c)}
                      onChange={() => toggleCollector(c)}
                      className="accent-sky-500"
                    />
                    {c}
                  </label>
                ))}
              </div>
            </div>

            {probeResult && (
              <div
                className={`rounded-lg border p-3 text-xs ${
                  probeResult.ok
                    ? "border-emerald-500/40 bg-emerald-500/10 text-emerald-200"
                    : "border-rose-500/40 bg-rose-500/10 text-rose-200"
                }`}
              >
                <div className="flex items-center gap-1.5 font-semibold">
                  {probeResult.ok ? <CheckCircle2 className="h-4 w-4" /> : <XCircle className="h-4 w-4" />}
                  实时探测{probeResult.ok ? "成功" : "失败"}（{probeResult.protocol_used} · {probeResult.duration_ms}ms）
                </div>
                <p className="mt-1 opacity-90">{probeResult.message}</p>
                {probeResult.asset?.model && (
                  <p className="mt-1 font-mono text-[11px] opacity-80">
                    识别机型：{probeResult.asset.vendor} {probeResult.asset.model} ({probeResult.asset.serial_number})
                  </p>
                )}
              </div>
            )}

            <div className="flex items-center gap-2 pt-2">
              <button
                type="button"
                disabled={!bmcIp || probing}
                onClick={() => void handleProbe()}
                className="inline-flex items-center gap-1.5 rounded-lg border border-sky-500/40 bg-sky-500/10 px-3.5 py-2 text-xs font-medium text-sky-300 hover:bg-sky-500/20 disabled:opacity-50"
              >
                <Radar className="h-3.5 w-3.5" />
                {probing ? "正在通过 NATS 探测..." : "先实时探测"}
              </button>
              <button
                type="submit"
                disabled={saving}
                className="inline-flex items-center gap-1.5 rounded-lg bg-sky-600 px-4 py-2 text-xs font-medium text-white hover:bg-sky-500 disabled:opacity-50"
              >
                <Plus className="h-3.5 w-3.5" />
                {saving ? "保存中..." : editingId ? "更新配置" : "保存并纳管"}
              </button>
            </div>
          </>
        )}
      </form>

      {/* 右侧列表 */}
      <div className="rounded-xl border border-slate-800 bg-slate-900/70 lg:col-span-7">
        <div className="border-b border-slate-800 p-4">
          <h2 className="text-sm font-semibold text-slate-100">已纳管服务器 ({servers.length})</h2>
        </div>
        <div className="overflow-x-auto">
          <table className="w-full text-left text-xs">
            <thead className="border-b border-slate-800 bg-slate-950/60 text-slate-400">
              <tr>
                <th className="px-4 py-2.5 font-medium">BMC IP / 主机名</th>
                <th className="px-4 py-2.5 font-medium">状态</th>
                <th className="px-4 py-2.5 font-medium">Zone / 机柜</th>
                <th className="px-4 py-2.5 font-medium">协议</th>
                <th className="px-4 py-2.5 text-right font-medium">操作</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-800/70">
              {servers.map((s) => (
                <tr key={s.id} className="hover:bg-slate-800/30">
                  <td className="px-4 py-2.5">
                    <button
                      onClick={() => onSelectServer(s.id)}
                      className="font-mono font-medium text-sky-300 hover:underline"
                    >
                      {s.bmc_ip}
                    </button>
                    <div className="text-[11px] text-slate-500">{s.hostname || "未命名"}</div>
                  </td>
                  <td className="px-4 py-2.5">
                    <StatusBadge status={s.live?.status} />
                  </td>
                  <td className="px-4 py-2.5 text-slate-300">
                    <div>{s.zone_name}</div>
                    <div className="text-[11px] text-slate-500">
                      {s.rack_name ? `${s.rack_name}${s.u_pos ? ` · U${s.u_pos}` : ""}` : "—"}
                    </div>
                  </td>
                  <td className="px-4 py-2.5 text-slate-400">{s.live?.protocol_used || s.protocol_mode}</td>
                  <td className="px-4 py-2.5 text-right">
                    <div className="inline-flex items-center gap-1.5">
                      <button
                        onClick={() => startEdit(s)}
                        className="rounded border border-slate-700 px-2 py-1 text-[11px] text-slate-300 hover:bg-slate-800"
                      >
                        编辑
                      </button>
                      <button
                        onClick={() => void handleDelete(s)}
                        className="inline-flex items-center gap-1 rounded border border-rose-500/40 px-2 py-1 text-[11px] text-rose-300 hover:bg-rose-500/15"
                      >
                        <Trash2 className="h-3 w-3" />
                        删除
                      </button>
                    </div>
                  </td>
                </tr>
              ))}
              {servers.length === 0 && (
                <tr>
                  <td colSpan={5} className="px-4 py-10 text-center text-slate-500">
                    暂无服务器，请通过左侧表单添加或批量导入
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </div>

      <style>{`
        .input-box {
          width: 100%;
          height: 2.15rem;
          border-radius: 0.5rem;
          border: 1px solid rgb(51 65 85);
          background: rgb(2 6 23);
          padding: 0 0.65rem;
          font-size: 0.78rem;
          color: rgb(241 245 249);
        }
        .input-box:focus {
          outline: none;
          border-color: rgb(14 165 233);
        }
      `}</style>
    </div>
  );
}

function Field({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <label className="flex flex-col gap-1 text-xs text-slate-400">
      <span>{label}</span>
      {children}
    </label>
  );
}
