// The dashboard's way to the Worker's admin API.

export type Status = "active" | "suspended" | "revoked";
export type DisplayStatus = Status | "expired";
export type DurationType = "lifetime" | "daily" | "weekly" | "monthly" | "yearly" | "custom";
export type QuotaPeriod = "day" | "week" | "month" | "year" | "total";

export interface License {
  id: string;
  key: string;
  customer: string;
  email: string;
  notes: string;
  status: Status;
  display_status: DisplayStatus;
  duration_type: DurationType;
  duration_days: number | null;
  starts_on: "activation" | "creation";
  expires_at: number | null;
  activated_at: number | null;
  quota_limit: number | null;
  quota_period: QuotaPeriod;
  max_devices: number;
  created_at: number;
  updated_at: number;
  devices?: number;
  used?: number;
}

export interface Device {
  id: string;
  license_id: string;
  device_id: string;
  name: string;
  os: string;
  app_version: string;
  ip: string;
  country: string;
  status: "active" | "revoked";
  first_seen: number;
  last_seen: number;
  license_key?: string;
  customer?: string;
}

export interface Quota {
  limit: number | null;
  period: QuotaPeriod;
  used: number;
  remaining: number | null;
  resets_at: number | null;
}

export interface Event {
  id: number;
  license_id: string | null;
  device_id: string | null;
  type: string;
  detail: string;
  ip: string;
  created_at: number;
  license_key?: string | null;
  customer?: string | null;
}

export interface LicenseDetail {
  license: License;
  quota: Quota;
  devices: Device[];
  events: Event[];
  downloads: { item: string; device_id: string; created_at: number }[];
}

export interface Stats {
  total: number;
  active: number;
  expired: number;
  disabled: number;
  unused: number;
  devices: number;
  devices_today: number;
  downloads_today: number;
  downloads_week: number;
  daily: { day: string; n: number }[];
}

const TOKEN = "admin-session";

export const session = {
  get: () => localStorage.getItem(TOKEN),
  set: (t: string) => localStorage.setItem(TOKEN, t),
  clear: () => localStorage.removeItem(TOKEN),
};

export class ApiError extends Error {
  constructor(readonly status: number, message: string) {
    super(message);
  }
}

let onUnauthorized = () => {};
export const setUnauthorizedHandler = (fn: () => void) => (onUnauthorized = fn);

async function call<T>(method: string, path: string, data?: unknown): Promise<T> {
  const headers: Record<string, string> = {};
  const token = session.get();
  if (token) headers.authorization = `Bearer ${token}`;
  if (data !== undefined) headers["content-type"] = "application/json";
  const res = await fetch(`/api/admin${path}`, {
    method,
    headers,
    body: data === undefined ? undefined : JSON.stringify(data),
  });
  const body = await res.json().catch(() => ({}));
  if (!res.ok) {
    if (res.status === 401 && path !== "/login") {
      session.clear();
      onUnauthorized();
    }
    throw new ApiError(res.status, body.message ?? `Request failed (${res.status})`);
  }
  return body as T;
}

export interface PlanInput {
  customer?: string;
  email?: string;
  notes?: string;
  duration_type?: DurationType;
  duration_days?: number | null;
  starts_on?: "activation" | "creation";
  quota_limit?: number | null;
  quota_period?: QuotaPeriod;
  max_devices?: number;
  status?: Status;
  expires_at?: number | null;
}

export const api = {
  login: (password: string) => call<{ token: string }>("POST", "/login", { password }),
  stats: () => call<Stats>("GET", "/stats"),
  events: (limit = 50) => call<{ events: Event[] }>("GET", `/events?limit=${limit}`),
  licenses: (q = "", status = "") =>
    call<{ licenses: License[] }>("GET", `/licenses?q=${encodeURIComponent(q)}&status=${encodeURIComponent(status)}`),
  license: (id: string) => call<LicenseDetail>("GET", `/licenses/${id}`),
  create: (input: PlanInput & { count: number }) => call<{ licenses: License[] }>("POST", "/licenses", input),
  update: (id: string, input: PlanInput) => call<LicenseDetail>("PATCH", `/licenses/${id}`, input),
  extend: (id: string, days: number) => call<LicenseDetail>("POST", `/licenses/${id}/extend`, { days }),
  resetUsage: (id: string) => call<LicenseDetail>("POST", `/licenses/${id}/reset-usage`, {}),
  remove: (id: string) => call<{ ok: true }>("DELETE", `/licenses/${id}`),
  devices: (q = "") => call<{ devices: Device[] }>("GET", `/devices?q=${encodeURIComponent(q)}`),
  setDevice: (id: string, status: "active" | "revoked") => call<{ ok: true }>("PATCH", `/devices/${id}`, { status }),
  removeDevice: (id: string) => call<{ ok: true }>("DELETE", `/devices/${id}`),
};
