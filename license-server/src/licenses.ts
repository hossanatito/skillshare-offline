import { type DurationType, type QuotaPeriod, periodOf } from "./periods";
import { ApiError, type Env } from "./util";

export interface License {
  id: string;
  key: string;
  customer: string;
  email: string;
  notes: string;
  status: "active" | "suspended" | "revoked";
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
}

export interface Quota {
  limit: number | null;
  period: QuotaPeriod;
  used: number;
  remaining: number | null;
  resets_at: number | null;
}

export async function licenseByKey(env: Env, key: string): Promise<License | null> {
  return env.DB.prepare("SELECT * FROM licenses WHERE key = ?").bind(key).first<License>();
}

export async function licenseById(env: Env, id: string): Promise<License | null> {
  return env.DB.prepare("SELECT * FROM licenses WHERE id = ?").bind(id).first<License>();
}

/** Fails unless the license may be used right now. */
export function assertUsable(lic: License, now: number): void {
  if (lic.status === "suspended") {
    throw new ApiError(403, "license_suspended", "This license is suspended. Contact the seller.");
  }
  if (lic.status === "revoked") {
    throw new ApiError(403, "license_revoked", "This license was revoked.");
  }
  if (lic.expires_at !== null && lic.expires_at <= now) {
    throw new ApiError(403, "license_expired", "This license has expired.", { expires_at: lic.expires_at });
  }
}

/** How much of the license's quota the current period has used. */
export async function quotaOf(env: Env, lic: License, now: number): Promise<Quota> {
  const { key, resetsAt } = periodOf(lic.quota_period, now);
  const row = await env.DB.prepare("SELECT COUNT(*) AS n FROM usage WHERE license_id = ? AND period_key = ?")
    .bind(lic.id, key)
    .first<{ n: number }>();
  const used = row?.n ?? 0;
  return {
    limit: lic.quota_limit,
    period: lic.quota_period,
    used,
    remaining: lic.quota_limit === null ? null : Math.max(0, lic.quota_limit - used),
    resets_at: resetsAt,
  };
}

/** The license's status as people see it: "expired" once its time ran out. */
export function displayStatus(lic: License, now: number): string {
  if (lic.status === "active" && lic.expires_at !== null && lic.expires_at <= now) return "expired";
  return lic.status;
}

export async function logEvent(
  env: Env,
  e: { license_id?: string | null; device_id?: string | null; type: string; detail?: string; ip?: string },
): Promise<void> {
  await env.DB.prepare(
    "INSERT INTO events (license_id, device_id, type, detail, ip, created_at) VALUES (?, ?, ?, ?, ?, ?)",
  )
    .bind(e.license_id ?? null, e.device_id ?? null, e.type, e.detail ?? "", e.ip ?? "", Date.now())
    .run();
}

// ---- throttling of failed attempts, per IP ----

const WINDOW_MS = 15 * 60_000;

export async function assertNotThrottled(env: Env, ip: string, kind: string, max: number): Promise<void> {
  if (!ip) return;
  const since = Date.now() - WINDOW_MS;
  const row = await env.DB.prepare("SELECT COUNT(*) AS n FROM attempts WHERE ip = ? AND kind = ? AND created_at > ?")
    .bind(ip, kind, since)
    .first<{ n: number }>();
  if ((row?.n ?? 0) >= max) {
    throw new ApiError(429, "too_many_attempts", "Too many failed attempts. Try again in 15 minutes.");
  }
}

export async function recordFailure(env: Env, ip: string, kind: string): Promise<void> {
  if (!ip) return;
  const now = Date.now();
  await env.DB.batch([
    env.DB.prepare("INSERT INTO attempts (ip, kind, created_at) VALUES (?, ?, ?)").bind(ip, kind, now),
    env.DB.prepare("DELETE FROM attempts WHERE created_at < ?").bind(now - WINDOW_MS),
  ]);
}
