// The dashboard's API. Every route but /login needs the session token that
// /login hands out for the admin password.

import { checkSession, newSession, sameSecret } from "./crypto";
import {
  type Device,
  type License,
  assertNotThrottled,
  displayStatus,
  licenseById,
  logEvent,
  quotaOf,
  recordFailure,
} from "./licenses";
import { DURATION_TYPES, type DurationType, QUOTA_PERIODS, type QuotaPeriod, expiryFrom, periodOf } from "./periods";
import { ApiError, type Env, body, clientIP, json, newId, newLicenseKey, str } from "./util";

const SESSION_TTL = 12 * 3_600_000;
const MAX_FAILED_LOGINS = 10;

export async function handleAdmin(req: Request, env: Env, path: string): Promise<Response> {
  if (!env.ADMIN_PASSWORD || env.ADMIN_PASSWORD.length < 8) {
    throw new ApiError(500, "not_configured", "Set the ADMIN_PASSWORD secret (8+ characters) first.");
  }
  if (path === "/api/admin/login" && req.method === "POST") return login(req, env);

  const auth = req.headers.get("authorization") ?? "";
  const token = auth.startsWith("Bearer ") ? auth.slice(7) : "";
  if (!token || !(await checkSession(env.ADMIN_PASSWORD, token))) {
    throw new ApiError(401, "unauthorized", "Sign in again.");
  }

  const m = req.method;
  const parts = path.replace(/^\/api\/admin\/?/, "").split("/").filter(Boolean);
  const [res, id, action] = parts;

  if (res === "session" && m === "GET") return json({ ok: true });
  if (res === "stats" && m === "GET") return stats(env);
  if (res === "events" && m === "GET") return events(env, new URL(req.url));
  if (res === "devices" && !id && m === "GET") return listDevices(env, new URL(req.url));
  if (res === "devices" && id && !action && m === "PATCH") return patchDevice(req, env, id);
  if (res === "devices" && id && !action && m === "DELETE") return deleteDevice(req, env, id);
  if (res === "licenses") {
    if (!id && m === "GET") return listLicenses(env, new URL(req.url));
    if (!id && m === "POST") return createLicenses(req, env);
    if (id && !action && m === "GET") return getLicense(env, id);
    if (id && !action && m === "PATCH") return patchLicense(req, env, id);
    if (id && !action && m === "DELETE") return deleteLicense(req, env, id);
    if (id && action === "extend" && m === "POST") return extendLicense(req, env, id);
    if (id && action === "reset-usage" && m === "POST") return resetUsage(req, env, id);
  }
  throw new ApiError(404, "not_found", "No such endpoint");
}

async function login(req: Request, env: Env): Promise<Response> {
  const ip = clientIP(req);
  await assertNotThrottled(env, ip, "login", MAX_FAILED_LOGINS);
  const data = await body(req);
  const password = typeof data.password === "string" ? data.password : "";
  if (!(await sameSecret(password, env.ADMIN_PASSWORD))) {
    await recordFailure(env, ip, "login");
    await logEvent(env, { type: "admin_login_failed", ip });
    throw new ApiError(401, "wrong_password", "Wrong password.");
  }
  await logEvent(env, { type: "admin_login", ip });
  return json({ token: await newSession(env.ADMIN_PASSWORD, SESSION_TTL), expires_at: Date.now() + SESSION_TTL });
}

// ---- reading ----

/** SQL that counts a license's usage in its current quota period. */
function usageSql(now: number) {
  const keys = QUOTA_PERIODS.map((p) => periodOf(p, now).key);
  const sql = `(SELECT COUNT(*) FROM usage u WHERE u.license_id = l.id AND u.period_key = CASE l.quota_period
    WHEN 'day' THEN ? WHEN 'week' THEN ? WHEN 'month' THEN ? WHEN 'year' THEN ? ELSE ? END)`;
  return { sql, keys };
}

function present(row: License & { devices?: number; used?: number }, now: number) {
  return { ...row, display_status: displayStatus(row, now) };
}

async function listLicenses(env: Env, url: URL): Promise<Response> {
  const now = Date.now();
  const q = (url.searchParams.get("q") ?? "").trim();
  const status = url.searchParams.get("status") ?? "";
  const { sql, keys } = usageSql(now);
  const where: string[] = [];
  const binds: unknown[] = [...keys];
  if (q) {
    where.push("(l.key LIKE ? OR l.customer LIKE ? OR l.email LIKE ? OR l.notes LIKE ?)");
    const like = `%${q}%`;
    binds.push(like, like, like, like);
  }
  if (status === "expired") {
    where.push("l.status = 'active' AND l.expires_at IS NOT NULL AND l.expires_at <= ?");
    binds.push(now);
  } else if (status === "active") {
    where.push("l.status = 'active' AND (l.expires_at IS NULL OR l.expires_at > ?)");
    binds.push(now);
  } else if (status === "unused") {
    where.push("l.activated_at IS NULL");
  } else if (status === "suspended" || status === "revoked") {
    where.push("l.status = ?");
    binds.push(status);
  }
  const rows = await env.DB.prepare(
    `SELECT l.*,
       (SELECT COUNT(*) FROM devices d WHERE d.license_id = l.id AND d.status = 'active') AS devices,
       ${sql} AS used
     FROM licenses l ${where.length ? "WHERE " + where.join(" AND ") : ""}
     ORDER BY l.created_at DESC LIMIT 500`,
  )
    .bind(...binds)
    .all<License & { devices: number; used: number }>();
  return json({ licenses: rows.results.map((r) => present(r, now)) });
}

async function getLicense(env: Env, id: string): Promise<Response> {
  const now = Date.now();
  const lic = await licenseById(env, id);
  if (!lic) throw new ApiError(404, "not_found", "No such license");
  const [devices, events, quota, history] = await Promise.all([
    env.DB.prepare("SELECT * FROM devices WHERE license_id = ? ORDER BY last_seen DESC").bind(id).all<Device>(),
    env.DB.prepare("SELECT * FROM events WHERE license_id = ? ORDER BY created_at DESC LIMIT 50").bind(id).all(),
    quotaOf(env, lic, now),
    env.DB.prepare(
      "SELECT item, device_id, created_at FROM usage WHERE license_id = ? ORDER BY created_at DESC LIMIT 50",
    )
      .bind(id)
      .all(),
  ]);
  return json({
    license: present(lic, now),
    quota,
    devices: devices.results,
    events: events.results,
    downloads: history.results,
  });
}

async function listDevices(env: Env, url: URL): Promise<Response> {
  const q = (url.searchParams.get("q") ?? "").trim();
  const like = `%${q}%`;
  const rows = await env.DB.prepare(
    `SELECT d.*, l.key AS license_key, l.customer AS customer
     FROM devices d JOIN licenses l ON l.id = d.license_id
     ${q ? "WHERE d.name LIKE ? OR d.os LIKE ? OR d.ip LIKE ? OR l.key LIKE ? OR l.customer LIKE ?" : ""}
     ORDER BY d.last_seen DESC LIMIT 500`,
  )
    .bind(...(q ? [like, like, like, like, like] : []))
    .all();
  return json({ devices: rows.results });
}

async function events(env: Env, url: URL): Promise<Response> {
  const limit = Math.min(200, Math.max(1, Number(url.searchParams.get("limit") ?? 50)));
  const rows = await env.DB.prepare(
    `SELECT e.*, l.key AS license_key, l.customer AS customer
     FROM events e LEFT JOIN licenses l ON l.id = e.license_id
     ORDER BY e.created_at DESC LIMIT ?`,
  )
    .bind(limit)
    .all();
  return json({ events: rows.results });
}

async function stats(env: Env): Promise<Response> {
  const now = Date.now();
  const day = periodOf("day", now);
  const row = await env.DB.prepare(
    `SELECT
       (SELECT COUNT(*) FROM licenses) AS total,
       (SELECT COUNT(*) FROM licenses WHERE status = 'active' AND (expires_at IS NULL OR expires_at > ?1)) AS active,
       (SELECT COUNT(*) FROM licenses WHERE status = 'active' AND expires_at IS NOT NULL AND expires_at <= ?1) AS expired,
       (SELECT COUNT(*) FROM licenses WHERE status IN ('suspended', 'revoked')) AS disabled,
       (SELECT COUNT(*) FROM licenses WHERE activated_at IS NULL) AS unused,
       (SELECT COUNT(*) FROM devices WHERE status = 'active') AS devices,
       (SELECT COUNT(*) FROM devices WHERE last_seen > ?2) AS devices_today,
       (SELECT COUNT(*) FROM usage WHERE created_at >= ?3) AS downloads_today,
       (SELECT COUNT(*) FROM usage WHERE created_at >= ?4) AS downloads_week`,
  )
    .bind(now, now - 86_400_000, (day.resetsAt ?? now) - 86_400_000, now - 7 * 86_400_000)
    .first();
  const daily = await env.DB.prepare(
    `SELECT strftime('%Y-%m-%d', created_at / 1000, 'unixepoch') AS day, COUNT(*) AS n
     FROM usage WHERE created_at >= ? GROUP BY day ORDER BY day`,
  )
    .bind(now - 14 * 86_400_000)
    .all();
  return json({ ...row, daily: daily.results });
}

// ---- writing ----

interface Plan {
  duration_type: DurationType;
  duration_days: number | null;
  starts_on: "activation" | "creation";
  quota_limit: number | null;
  quota_period: QuotaPeriod;
  max_devices: number;
}

function intOrNull(v: unknown, field: string, min: number, max: number): number | null {
  if (v === null || v === undefined || v === "") return null;
  const n = Number(v);
  if (!Number.isInteger(n) || n < min || n > max) {
    throw new ApiError(400, "bad_field", `${field} must be a whole number from ${min} to ${max}`);
  }
  return n;
}

function readPlan(data: Record<string, unknown>, base?: License): Plan {
  const duration_type = (data.duration_type ?? base?.duration_type ?? "lifetime") as DurationType;
  if (!DURATION_TYPES.includes(duration_type)) throw new ApiError(400, "bad_field", "Unknown duration_type");
  const duration_days =
    duration_type === "custom"
      ? intOrNull(data.duration_days ?? base?.duration_days, "duration_days", 1, 36500)
      : null;
  if (duration_type === "custom" && duration_days === null) {
    throw new ApiError(400, "bad_field", "A custom duration needs duration_days");
  }
  const starts_on = (data.starts_on ?? base?.starts_on ?? "activation") as Plan["starts_on"];
  if (starts_on !== "activation" && starts_on !== "creation") throw new ApiError(400, "bad_field", "Unknown starts_on");
  const quota_limit = "quota_limit" in data ? intOrNull(data.quota_limit, "quota_limit", 0, 1_000_000) : (base?.quota_limit ?? null);
  const quota_period = (data.quota_period ?? base?.quota_period ?? "day") as QuotaPeriod;
  if (!QUOTA_PERIODS.includes(quota_period)) throw new ApiError(400, "bad_field", "Unknown quota_period");
  const max_devices = intOrNull(data.max_devices ?? base?.max_devices ?? 1, "max_devices", 1, 1000) ?? 1;
  return { duration_type, duration_days, starts_on, quota_limit, quota_period, max_devices };
}

async function createLicenses(req: Request, env: Env): Promise<Response> {
  const data = await body(req);
  const plan = readPlan(data);
  const count = intOrNull(data.count ?? 1, "count", 1, 100) ?? 1;
  const now = Date.now();
  const expires_at = plan.starts_on === "creation" ? expiryFrom(plan.duration_type, plan.duration_days, now) : null;
  const meta = { customer: str(data.customer, 120), email: str(data.email, 200), notes: str(data.notes, 2000) };

  const created: License[] = [];
  const stmts = [];
  for (let i = 0; i < count; i++) {
    const lic: License = {
      id: newId(),
      key: newLicenseKey(),
      ...meta,
      status: "active",
      ...plan,
      expires_at,
      activated_at: null,
      created_at: now,
      updated_at: now,
    };
    created.push(lic);
    stmts.push(
      env.DB.prepare(
        `INSERT INTO licenses (id, key, customer, email, notes, status, duration_type, duration_days, starts_on,
           expires_at, activated_at, quota_limit, quota_period, max_devices, created_at, updated_at)
         VALUES (?, ?, ?, ?, ?, 'active', ?, ?, ?, ?, NULL, ?, ?, ?, ?, ?)`,
      ).bind(
        lic.id, lic.key, lic.customer, lic.email, lic.notes, lic.duration_type, lic.duration_days, lic.starts_on,
        lic.expires_at, lic.quota_limit, lic.quota_period, lic.max_devices, now, now,
      ),
      env.DB.prepare("INSERT INTO events (license_id, type, detail, ip, created_at) VALUES (?, 'created', ?, ?, ?)").bind(
        lic.id, describePlan(lic), clientIP(req), now,
      ),
    );
  }
  await env.DB.batch(stmts);
  return json({ licenses: created.map((l) => present(l, now)) }, 201);
}

function describePlan(p: Plan): string {
  const d = p.duration_type === "custom" ? `${p.duration_days} days` : p.duration_type;
  const q = p.quota_limit === null ? "unlimited downloads" : `${p.quota_limit} downloads/${p.quota_period}`;
  return `${d}, ${q}, ${p.max_devices} device${p.max_devices === 1 ? "" : "s"}`;
}

async function patchLicense(req: Request, env: Env, id: string): Promise<Response> {
  const lic = await licenseById(env, id);
  if (!lic) throw new ApiError(404, "not_found", "No such license");
  const data = await body(req);
  const now = Date.now();
  const plan = readPlan(data, lic);
  const next: License = { ...lic, ...plan, updated_at: now };
  for (const f of ["customer", "email", "notes"] as const) {
    if (f in data) next[f] = str(data[f], f === "notes" ? 2000 : 200);
  }
  if ("status" in data) {
    if (!["active", "suspended", "revoked"].includes(String(data.status))) {
      throw new ApiError(400, "bad_field", "Unknown status");
    }
    next.status = data.status as License["status"];
  }
  // A changed duration runs from when the license started.
  const durationChanged = next.duration_type !== lic.duration_type || next.duration_days !== lic.duration_days;
  if (durationChanged) {
    const start = lic.activated_at ?? (lic.starts_on === "creation" ? lic.created_at : null);
    next.expires_at = start === null ? null : expiryFrom(next.duration_type, next.duration_days, start);
  }
  // An explicit expiry wins: a time in ms, or null for never.
  if ("expires_at" in data) {
    next.expires_at = intOrNull(data.expires_at, "expires_at", 0, 8_640_000_000_000_000);
  }

  await env.DB.prepare(
    `UPDATE licenses SET customer = ?, email = ?, notes = ?, status = ?, duration_type = ?, duration_days = ?,
       starts_on = ?, expires_at = ?, quota_limit = ?, quota_period = ?, max_devices = ?, updated_at = ?
     WHERE id = ?`,
  )
    .bind(
      next.customer, next.email, next.notes, next.status, next.duration_type, next.duration_days, next.starts_on,
      next.expires_at, next.quota_limit, next.quota_period, next.max_devices, now, id,
    )
    .run();
  const what = next.status !== lic.status ? `status: ${lic.status} → ${next.status}` : describePlan(next);
  await logEvent(env, { license_id: id, type: next.status !== lic.status ? "status" : "updated", detail: what, ip: clientIP(req) });
  return getLicense(env, id);
}

async function extendLicense(req: Request, env: Env, id: string): Promise<Response> {
  const lic = await licenseById(env, id);
  if (!lic) throw new ApiError(404, "not_found", "No such license");
  const data = await body(req);
  const days = intOrNull(data.days, "days", 1, 36500);
  if (days === null) throw new ApiError(400, "bad_field", "days is required");
  const now = Date.now();
  // Extending an expired license adds the days to today, not to the past.
  const from = Math.max(lic.expires_at ?? now, now);
  const expires = lic.expires_at === null && lic.duration_type === "lifetime" ? null : from + days * 86_400_000;
  await env.DB.prepare("UPDATE licenses SET expires_at = ?, updated_at = ? WHERE id = ?").bind(expires, now, id).run();
  await logEvent(env, { license_id: id, type: "extended", detail: `+${days} days`, ip: clientIP(req) });
  return getLicense(env, id);
}

async function resetUsage(req: Request, env: Env, id: string): Promise<Response> {
  const lic = await licenseById(env, id);
  if (!lic) throw new ApiError(404, "not_found", "No such license");
  const { key } = periodOf(lic.quota_period, Date.now());
  await env.DB.prepare("DELETE FROM usage WHERE license_id = ? AND period_key = ?").bind(id, key).run();
  await logEvent(env, { license_id: id, type: "usage_reset", detail: key, ip: clientIP(req) });
  return getLicense(env, id);
}

async function deleteLicense(req: Request, env: Env, id: string): Promise<Response> {
  const lic = await licenseById(env, id);
  if (!lic) throw new ApiError(404, "not_found", "No such license");
  await env.DB.batch([
    env.DB.prepare("DELETE FROM usage WHERE license_id = ?").bind(id),
    env.DB.prepare("DELETE FROM devices WHERE license_id = ?").bind(id),
    env.DB.prepare("DELETE FROM events WHERE license_id = ?").bind(id),
    env.DB.prepare("DELETE FROM licenses WHERE id = ?").bind(id),
  ]);
  await logEvent(env, { type: "deleted", detail: `${lic.key} ${lic.customer}`.trim(), ip: clientIP(req) });
  return json({ ok: true });
}

async function patchDevice(req: Request, env: Env, id: string): Promise<Response> {
  const dev = await env.DB.prepare("SELECT * FROM devices WHERE id = ?").bind(id).first<Device>();
  if (!dev) throw new ApiError(404, "not_found", "No such device");
  const data = await body(req);
  const status = String(data.status);
  if (status !== "active" && status !== "revoked") throw new ApiError(400, "bad_field", "Unknown status");
  await env.DB.prepare("UPDATE devices SET status = ? WHERE id = ?").bind(status, id).run();
  await logEvent(env, {
    license_id: dev.license_id,
    device_id: dev.device_id,
    type: status === "revoked" ? "device_revoked" : "device_restored",
    detail: dev.name,
    ip: clientIP(req),
  });
  return json({ ok: true });
}

async function deleteDevice(req: Request, env: Env, id: string): Promise<Response> {
  const dev = await env.DB.prepare("SELECT * FROM devices WHERE id = ?").bind(id).first<Device>();
  if (!dev) throw new ApiError(404, "not_found", "No such device");
  await env.DB.prepare("DELETE FROM devices WHERE id = ?").bind(id).run();
  await logEvent(env, {
    license_id: dev.license_id,
    device_id: dev.device_id,
    type: "device_removed",
    detail: dev.name,
    ip: clientIP(req),
  });
  return json({ ok: true });
}
