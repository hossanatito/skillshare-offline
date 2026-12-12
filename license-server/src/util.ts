export interface Env {
  DB: D1Database;
  ASSETS: Fetcher;
  ADMIN_PASSWORD: string;
  SIGNING_KEY: string;
  TOKEN_TTL_HOURS?: string;
}

/** An error the API reports to the caller as { error, message }. */
export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
    readonly extra: Record<string, unknown> = {},
  ) {
    super(message);
  }
}

export function json(data: unknown, status = 200): Response {
  return new Response(JSON.stringify(data), {
    status,
    headers: {
      "content-type": "application/json; charset=utf-8",
      "cache-control": "no-store",
      "x-content-type-options": "nosniff",
    },
  });
}

export function errorResponse(err: ApiError): Response {
  return json({ error: err.code, message: err.message, ...err.extra }, err.status);
}

/** Reads a JSON object body, or fails with a 400. */
export async function body(req: Request): Promise<Record<string, unknown>> {
  if (Number(req.headers.get("content-length") ?? 0) > 64 * 1024) {
    throw new ApiError(413, "too_large", "Request body is too large");
  }
  let data: unknown;
  try {
    data = await req.json();
  } catch {
    throw new ApiError(400, "bad_json", "Request body must be JSON");
  }
  if (!data || typeof data !== "object" || Array.isArray(data)) {
    throw new ApiError(400, "bad_json", "Request body must be a JSON object");
  }
  return data as Record<string, unknown>;
}

/** A string field, trimmed and capped; "" when missing. */
export function str(v: unknown, max = 200): string {
  return typeof v === "string" ? v.trim().slice(0, max) : "";
}

export function requireStr(data: Record<string, unknown>, field: string, max = 200): string {
  const v = str(data[field], max);
  if (!v) throw new ApiError(400, "missing_field", `${field} is required`);
  return v;
}

export function clientIP(req: Request): string {
  return req.headers.get("cf-connecting-ip") ?? "";
}

export function clientCountry(req: Request): string {
  return ((req as Request & { cf?: { country?: string } }).cf?.country ?? "").slice(0, 2);
}

export function newId(): string {
  return crypto.randomUUID();
}

// No 0/O, 1/I: keys are read aloud and typed by people. 32 symbols, so every
// random byte maps evenly onto one of them.
const KEY_ALPHABET = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789";

/** A new license key: SSO-XXXXX-XXXXX-XXXXX-XXXXX-XXXXX, 125 random bits. */
export function newLicenseKey(): string {
  const bytes = crypto.getRandomValues(new Uint8Array(25));
  const chars = Array.from(bytes, (b) => KEY_ALPHABET[b & 31]);
  const groups = [];
  for (let i = 0; i < 25; i += 5) groups.push(chars.slice(i, i + 5).join(""));
  return "SSO-" + groups.join("-");
}

/** Normalises what a user typed into the key's canonical form. */
export function normalizeKey(input: string): string {
  return input.toUpperCase().replace(/\s+/g, "");
}

export function b64url(bytes: ArrayBuffer | Uint8Array): string {
  const arr = bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes);
  let s = "";
  for (const b of arr) s += String.fromCharCode(b);
  return btoa(s).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

export function fromB64url(s: string): Uint8Array {
  const b64 = s.replace(/-/g, "+").replace(/_/g, "/") + "===".slice((s.length + 3) % 4);
  return Uint8Array.from(atob(b64), (c) => c.charCodeAt(0));
}

export function fromB64(s: string): Uint8Array {
  return Uint8Array.from(atob(s.trim()), (c) => c.charCodeAt(0));
}
