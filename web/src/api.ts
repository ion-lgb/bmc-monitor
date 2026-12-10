import type {
  BatchImportResult,
  CollectorHeartbeat,
  HostMetricPoint,
  OverviewSummary,
  PowerSeriesPoint,
  ProbeResponse,
  Rack,
  RackView,
  SELEvent,
  SensorSeries,
  ServerItem,
  Site,
  Zone,
} from "./types";

async function req<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, {
    headers: { "Content-Type": "application/json", ...(init?.headers || {}) },
    ...init,
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw new Error(data.error || `请求失败 (HTTP ${res.status})`);
  }
  return data as T;
}

export const api = {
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
};
