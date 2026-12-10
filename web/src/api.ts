import type {
  AlertEvent,
  AlertRule,
  AlertSilence,
  AuditLogItem,
  AuthMe,
  BatchImportResult,
  CollectorHeartbeat,
  HostMetricPoint,
  NotificationChannel,
  OverviewSummary,
  PowerSeriesPoint,
  ProbeResponse,
  Rack,
  RackView,
  SELEvent,
  SensorSeries,
  ServerItem,
  ShareTokenItem,
  Site,
  UserItem,
  Zone,
} from "./types";

let activeShareToken = "";

export function setShareToken(tok: string) {
  activeShareToken = tok.trim();
}

export function getShareToken(): string {
  return activeShareToken;
}

async function req<T>(url: string, init?: RequestInit): Promise<T> {
  const headers: Record<string, string> = {
    "Content-Type": "application/json",
    ...((init?.headers as Record<string, string>) || {}),
  };
  if (activeShareToken) {
    headers["X-Share-Token"] = activeShareToken;
  }
  const res = await fetch(url, {
    credentials: "include",
    ...init,
    headers,
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw new Error(data.error || `请求失败 (HTTP ${res.status})`);
  }
  return data as T;
}

export const api = {
  // 认证
  me: () => req<AuthMe>("/api/v1/auth/me"),
  login: (username: string, password: string) =>
    req<{ user: UserItem; token: string }>("/api/v1/auth/login", {
      method: "POST",
      body: JSON.stringify({ username, password }),
    }),
  logout: () => req<{ ok: boolean }>("/api/v1/auth/logout", { method: "POST" }),

  // 拓扑
  listSites: () => req<{ sites: Site[] }>("/api/v1/sites"),
  createSite: (payload: Record<string, unknown>) =>
    req<Site>("/api/v1/sites", { method: "POST", body: JSON.stringify(payload) }),
  listRacks: (siteId?: string) =>
    req<{ racks: Rack[] }>(
      siteId ? `/api/v1/racks?site_id=${encodeURIComponent(siteId)}` : "/api/v1/racks",
    ),
  createRack: (payload: Record<string, unknown>) =>
    req<Rack>("/api/v1/racks", { method: "POST", body: JSON.stringify(payload) }),
  deleteRack: (id: string) =>
    req<{ deleted: boolean }>(`/api/v1/racks/${encodeURIComponent(id)}`, { method: "DELETE" }),
  listRackViews: (siteId?: string) =>
    req<{ racks: RackView[] }>(
      siteId ? `/api/v1/racks/view?site_id=${encodeURIComponent(siteId)}` : "/api/v1/racks/view",
    ),
  listZones: () => req<{ zones: Zone[] }>("/api/v1/zones"),
  createZone: (payload: Record<string, unknown>) =>
    req<Zone>("/api/v1/zones", { method: "POST", body: JSON.stringify(payload) }),
  deleteZone: (id: string) =>
    req<{ deleted: boolean }>(`/api/v1/zones/${encodeURIComponent(id)}`, { method: "DELETE" }),
  listCollectors: () => req<{ collectors: CollectorHeartbeat[] }>("/api/v1/collectors"),

  // 服务器
  listServers: (siteId?: string) =>
    req<{ servers: ServerItem[] }>(
      siteId ? `/api/v1/servers?site_id=${encodeURIComponent(siteId)}` : "/api/v1/servers",
    ),
  getServer: (id: string) => req<ServerItem>(`/api/v1/servers/${encodeURIComponent(id)}`),
  createServer: (payload: Record<string, unknown>) =>
    req<ServerItem>("/api/v1/servers", { method: "POST", body: JSON.stringify(payload) }),
  batchCreateServers: (servers: Array<Record<string, unknown>>) =>
    req<BatchImportResult>("/api/v1/servers/batch", {
      method: "POST",
      body: JSON.stringify({ servers }),
    }),
  updateServer: (id: string, payload: Record<string, unknown>) =>
    req<ServerItem>(`/api/v1/servers/${encodeURIComponent(id)}`, {
      method: "PUT",
      body: JSON.stringify(payload),
    }),
  deleteServer: (id: string) =>
    req<{ deleted: boolean }>(`/api/v1/servers/${encodeURIComponent(id)}`, { method: "DELETE" }),
  probeServer: (payload: Record<string, unknown>) =>
    req<ProbeResponse>("/api/v1/servers/probe", { method: "POST", body: JSON.stringify(payload) }),

  // 总览、时序与 SEL
  getOverviewSummary: (range: string, siteId?: string) => {
    const q = new URLSearchParams({ range });
    if (siteId) q.set("site_id", siteId);
    return req<OverviewSummary>(`/api/v1/overview/summary?${q.toString()}`);
  },
  getOverviewPowerSeries: (range: string, siteId?: string) => {
    const q = new URLSearchParams({ range });
    if (siteId) q.set("site_id", siteId);
    return req<{ points: PowerSeriesPoint[] }>(`/api/v1/overview/power-series?${q.toString()}`);
  },
  getServerMetrics: (id: string, range: string) =>
    req<{ points: HostMetricPoint[] }>(
      `/api/v1/servers/${encodeURIComponent(id)}/metrics?range=${encodeURIComponent(range)}`,
    ),
  getServerSensors: (id: string, range: string) =>
    req<{ sensors: SensorSeries[] }>(
      `/api/v1/servers/${encodeURIComponent(id)}/sensors?range=${encodeURIComponent(range)}`,
    ),
  listServerSEL: (id: string, severity = "all", limit = 100) =>
    req<{ events: SELEvent[] }>(
      `/api/v1/servers/${encodeURIComponent(id)}/sel?severity=${encodeURIComponent(severity)}&limit=${limit}`,
    ),

  // 告警中心
  listAlertEvents: (status = "all", siteId?: string) => {
    const q = new URLSearchParams({ status });
    if (siteId) q.set("site_id", siteId);
    return req<{ events: AlertEvent[] }>(`/api/v1/alert-events?${q.toString()}`);
  },
  listAlertRules: () => req<{ rules: AlertRule[] }>("/api/v1/alert-rules"),
  createAlertRule: (payload: Record<string, unknown>) =>
    req<AlertRule>("/api/v1/alert-rules", { method: "POST", body: JSON.stringify(payload) }),
  updateAlertRule: (id: string, payload: Record<string, unknown>) =>
    req<AlertRule>(`/api/v1/alert-rules/${encodeURIComponent(id)}`, {
      method: "PUT",
      body: JSON.stringify(payload),
    }),
  deleteAlertRule: (id: string) =>
    req<{ deleted: boolean }>(`/api/v1/alert-rules/${encodeURIComponent(id)}`, { method: "DELETE" }),

  listAlertSilences: () => req<{ silences: AlertSilence[] }>("/api/v1/alert-silences"),
  createAlertSilence: (payload: Record<string, unknown>) =>
    req<AlertSilence>("/api/v1/alert-silences", { method: "POST", body: JSON.stringify(payload) }),
  deleteAlertSilence: (id: string) =>
    req<{ deleted: boolean }>(`/api/v1/alert-silences/${encodeURIComponent(id)}`, { method: "DELETE" }),

  listNotificationChannels: () => req<{ channels: NotificationChannel[] }>("/api/v1/notification-channels"),
  createNotificationChannel: (payload: Record<string, unknown>) =>
    req<NotificationChannel>("/api/v1/notification-channels", { method: "POST", body: JSON.stringify(payload) }),
  deleteNotificationChannel: (id: string) =>
    req<{ deleted: boolean }>(`/api/v1/notification-channels/${encodeURIComponent(id)}`, { method: "DELETE" }),
  testNotificationChannel: (id: string) =>
    req<{ ok: boolean; message?: string; error?: string }>(
      `/api/v1/notification-channels/${encodeURIComponent(id)}/test`,
      { method: "POST" },
    ),

  // 系统安全（Admin）
  listUsers: () => req<{ users: UserItem[] }>("/api/v1/users"),
  createUser: (payload: Record<string, unknown>) =>
    req<UserItem>("/api/v1/users", { method: "POST", body: JSON.stringify(payload) }),
  updateUser: (id: string, payload: Record<string, unknown>) =>
    req<UserItem>(`/api/v1/users/${encodeURIComponent(id)}`, { method: "PUT", body: JSON.stringify(payload) }),
  deleteUser: (id: string) =>
    req<{ deleted: boolean }>(`/api/v1/users/${encodeURIComponent(id)}`, { method: "DELETE" }),

  listShareTokens: () => req<{ tokens: ShareTokenItem[] }>("/api/v1/share-tokens"),
  createShareToken: (payload: Record<string, unknown>) =>
    req<{ share_token: ShareTokenItem; raw_token: string }>("/api/v1/share-tokens", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  deleteShareToken: (id: string) =>
    req<{ deleted: boolean }>(`/api/v1/share-tokens/${encodeURIComponent(id)}`, { method: "DELETE" }),

  listAuditLogs: (limit = 100) => req<{ logs: AuditLogItem[] }>(`/api/v1/audit-logs?limit=${limit}`),
};
