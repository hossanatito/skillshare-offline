// The API the app talks to. Every successful answer carries a token signed
// with the server's Ed25519 key; the app checks the signature with the public
// key built into it, and that the token names its own device and echoes the
// random nonce it sent, so neither a fake server nor a replayed answer passes.

import { signToken } from "./crypto";
import {
  type Device,
  type License,
  type Quota,
  assertNotThrottled,
  assertUsable,
  licenseByKey,
  logEvent,
  quotaOf,
  recordFailure,
} from "./licenses";
import { expiryFrom, periodOf } from "./periods";
import { ApiError, type Env, body, clientCountry, clientIP, json, newId, normalizeKey, requireStr, str } from "./util";

interface Ctx {
  env: Env;
  req: Request;
  data: Record<string, unknown>;
  ip: string;
  now: number;
}

const MAX_FAILED_ACTIVATIONS = 20;

const PERIOD_TEXT = { day: "today", week: "this week", month: "this month", year: "this year", total: "in total" };

export async function handleClient(req: Request, env: Env, path: string): Promise<Response> {
  if (req.method !== "POST") throw new ApiError(405, "method_not_allowed", "Use POST");
  const ctx: Ctx = { env, req, data: await body(req), ip: clientIP(req), now: Date.now() };
  switch (path) {
    case "/api/v1/activate":
      return activate(ctx);
    case "/api/v1/validate":
      return validate(ctx);
    case "/api/v1/consume":
      return consume(ctx);
    case "/api/v1/deactivate":
      return deactivate(ctx);
  }
  throw new ApiError(404, "not_found", "No such endpoint");
}

/** Reads the key, device and nonce every request carries. */
function common(ctx: Ctx) {
  const key = normalizeKey(requireStr(ctx.data, "key", 64));
  const deviceId = requireStr(ctx.data, "device_id", 128);
  const nonce = requireStr(ctx.data, "nonce", 128);
  if (!/^[A-Za-z0-9_-]{16,128}$/.test(nonce)) throw new ApiError(400, "bad_nonce", "nonce is malformed");
  if (!/^[A-Za-z0-9_-]{16,128}$/.test(deviceId)) throw new ApiError(400, "bad_device", "device_id is malformed");
  return { key, deviceId, nonce };
}

/** Finds the license by key, counting a miss against the caller's IP. */
async function findLicense(ctx: Ctx, key: string): Promise<License> {
  await assertNotThrottled(ctx.env, ctx.ip, "activate", MAX_FAILED_ACTIVATIONS);
  const lic = await licenseByKey(ctx.env, key);
  if (!lic) {
    await recordFailure(ctx.env, ctx.ip, "activate");
    throw new ApiError(404, "invalid_key", "That license key doesn't exist.");
  }
  return lic;
}

/** The device's row, which must exist and be active. */
async function activeDevice(ctx: Ctx, lic: License, deviceId: string): Promise<Device> {
  const dev = await ctx.env.DB.prepare("SELECT * FROM devices WHERE license_id = ? AND device_id = ?")
    .bind(lic.id, deviceId)
    .first<Device>();
  if (!dev) throw new ApiError(403, "not_activated", "This device isn't activated with this license.");
  if (dev.status === "revoked") throw new ApiError(403, "device_revoked", "This device's activation was revoked.");
  return dev;
}

async function touchDevice(ctx: Ctx, dev: Device): Promise<void> {
  const version = str(ctx.data.app_version, 40) || dev.app_version;
  await ctx.env.DB.prepare("UPDATE devices SET last_seen = ?, ip = ?, country = ?, app_version = ? WHERE id = ?")
    .bind(ctx.now, ctx.ip, clientCountry(ctx.req), version, dev.id)
    .run();
}

/** The signed answer the app keeps: what the license allows, for this device. */
async function issue(ctx: Ctx, lic: License, deviceId: string, nonce: string, quota: Quota, extra = {}) {
  const ttl = Math.max(1, Number(ctx.env.TOKEN_TTL_HOURS ?? 24)) * 3_600_000;
  let exp = ctx.now + ttl;
  if (lic.expires_at !== null) exp = Math.min(exp, lic.expires_at);
  const claims = {
    v: 1,
    lid: lic.id,
    key: lic.key,
    did: deviceId,
    customer: lic.customer,
    plan: lic.duration_type,
    license_expires_at: lic.expires_at,
    max_devices: lic.max_devices,
    quota,
    iat: ctx.now,
    exp,
    nonce,
    ...extra,
  };
  return json({ token: await signToken(ctx.env.SIGNING_KEY, claims) });
}

async function activate(ctx: Ctx): Promise<Response> {
  const { key, deviceId, nonce } = common(ctx);
  const lic = await findLicense(ctx, key);
  assertUsable(lic, ctx.now);
  const { env, now } = ctx;

  const existing = await env.DB.prepare("SELECT * FROM devices WHERE license_id = ? AND device_id = ?")
    .bind(lic.id, deviceId)
    .first<Device>();
  if (existing?.status === "revoked") {
    throw new ApiError(403, "device_revoked", "This device's activation was revoked.");
  }
  const meta = {
    name: str(ctx.data.device_name, 100),
    os: str(ctx.data.os, 60),
    version: str(ctx.data.app_version, 40),
  };
  if (existing) {
    await env.DB.prepare(
      "UPDATE devices SET name = ?, os = ?, app_version = ?, ip = ?, country = ?, last_seen = ? WHERE id = ?",
    )
      .bind(meta.name, meta.os, meta.version, ctx.ip, clientCountry(ctx.req), now, existing.id)
      .run();
  } else {
    // Only insert while the license has a free device slot, in one statement
    // so two machines activating at once can't both take the last one.
    const res = await env.DB.prepare(
      `INSERT INTO devices (id, license_id, device_id, name, os, app_version, ip, country, status, first_seen, last_seen)
       SELECT ?, ?, ?, ?, ?, ?, ?, ?, 'active', ?, ?
       WHERE (SELECT COUNT(*) FROM devices WHERE license_id = ? AND status = 'active') < ?`,
    )
      .bind(newId(), lic.id, deviceId, meta.name, meta.os, meta.version, ctx.ip, clientCountry(ctx.req), now, now, lic.id, lic.max_devices)
      .run();
    if (!res.meta.changes) {
      await logEvent(env, { license_id: lic.id, device_id: deviceId, type: "device_limit", detail: meta.name, ip: ctx.ip });
      throw new ApiError(
        403,
        "device_limit",
        `This license is already active on ${lic.max_devices} device${lic.max_devices === 1 ? "" : "s"}. Deactivate one first.`,
      );
    }
  }

  // The first activation starts the clock of a license that waits for it.
  if (lic.activated_at === null) {
    lic.activated_at = now;
    if (lic.starts_on === "activation" && lic.expires_at === null) {
      lic.expires_at = expiryFrom(lic.duration_type, lic.duration_days, now);
    }
    await env.DB.prepare("UPDATE licenses SET activated_at = ?, expires_at = ?, updated_at = ? WHERE id = ?")
      .bind(lic.activated_at, lic.expires_at, now, lic.id)
      .run();
  }

  await logEvent(env, {
    license_id: lic.id,
    device_id: deviceId,
    type: existing ? "reactivate" : "activate",
    detail: [meta.name, meta.os, meta.version].filter(Boolean).join(" · "),
    ip: ctx.ip,
  });
  return issue(ctx, lic, deviceId, nonce, await quotaOf(env, lic, now));
}

async function validate(ctx: Ctx): Promise<Response> {
  const { key, deviceId, nonce } = common(ctx);
  const lic = await findLicense(ctx, key);
  assertUsable(lic, ctx.now);
  const dev = await activeDevice(ctx, lic, deviceId);
  await touchDevice(ctx, dev);
  return issue(ctx, lic, deviceId, nonce, await quotaOf(ctx.env, lic, ctx.now));
}

/**
 * Counts one download against the quota, before the app starts it. The same
 * item (a class) counts once a period, so retrying or resuming it is free.
 */
async function consume(ctx: Ctx): Promise<Response> {
  const { key, deviceId, nonce } = common(ctx);
  const item = requireStr(ctx.data, "item", 200);
  const { env, now } = ctx;
  const lic = await findLicense(ctx, key);
  assertUsable(lic, now);
  const dev = await activeDevice(ctx, lic, deviceId);
  await touchDevice(ctx, dev);

  const { key: periodKey } = periodOf(lic.quota_period, now);
  const seen = await env.DB.prepare("SELECT 1 FROM usage WHERE license_id = ? AND period_key = ? AND item = ?")
    .bind(lic.id, periodKey, item)
    .first();
  let counted = false;
  if (!seen) {
    // Insert only while under the limit, in one statement, so parallel
    // requests can't overshoot it.
    const res = await env.DB.prepare(
      `INSERT OR IGNORE INTO usage (license_id, device_id, item, period_key, created_at)
       SELECT ?, ?, ?, ?, ?
       WHERE ? IS NULL OR (SELECT COUNT(*) FROM usage WHERE license_id = ? AND period_key = ?) < ?`,
    )
      .bind(lic.id, deviceId, item, periodKey, now, lic.quota_limit, lic.id, periodKey, lic.quota_limit)
      .run();
    counted = res.meta.changes > 0;
    if (!counted) {
      const quota = await quotaOf(env, lic, now);
      await logEvent(env, { license_id: lic.id, device_id: deviceId, type: "quota_exceeded", detail: item, ip: ctx.ip });
      throw new ApiError(
        429,
        "quota_exceeded",
        `Download limit reached: ${quota.used} of ${quota.limit} ${PERIOD_TEXT[lic.quota_period]}.`,
        { quota },
      );
    }
    await logEvent(env, { license_id: lic.id, device_id: deviceId, type: "download", detail: item, ip: ctx.ip });
  }
  return issue(ctx, lic, deviceId, nonce, await quotaOf(env, lic, now), { item, counted });
}

async function deactivate(ctx: Ctx): Promise<Response> {
  const { key, deviceId } = common(ctx);
  const lic = await findLicense(ctx, key);
  const dev = await activeDevice(ctx, lic, deviceId);
  await ctx.env.DB.prepare("DELETE FROM devices WHERE id = ?").bind(dev.id).run();
  await logEvent(ctx.env, { license_id: lic.id, device_id: deviceId, type: "deactivate", detail: dev.name, ip: ctx.ip });
  return json({ ok: true });
}
