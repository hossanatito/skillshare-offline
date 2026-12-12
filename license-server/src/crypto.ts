import { b64url, fromB64, fromB64url } from "./util";

// ---- license tokens: Ed25519, verified by the app with the public key ----

let signingKey: Promise<CryptoKey> | null = null;
let signingKeySource = "";

function key(pkcs8: string): Promise<CryptoKey> {
  if (!signingKey || signingKeySource !== pkcs8) {
    signingKeySource = pkcs8;
    signingKey = crypto.subtle.importKey("pkcs8", fromB64(pkcs8), { name: "Ed25519" }, false, ["sign"]);
  }
  return signingKey;
}

/**
 * Signs claims into a token: base64url(json) "." base64url(signature), the
 * signature being over the first part's bytes.
 */
export async function signToken(pkcs8: string, claims: object): Promise<string> {
  const payload = b64url(new TextEncoder().encode(JSON.stringify(claims)));
  const sig = await crypto.subtle.sign({ name: "Ed25519" }, await key(pkcs8), new TextEncoder().encode(payload));
  return payload + "." + b64url(sig);
}

// ---- admin sessions: HMAC-SHA256 keyed from the admin password ----

async function hmacKey(password: string): Promise<CryptoKey> {
  const raw = await crypto.subtle.digest("SHA-256", new TextEncoder().encode("admin-session:" + password));
  return crypto.subtle.importKey("raw", raw, { name: "HMAC", hash: "SHA-256" }, false, ["sign", "verify"]);
}

export async function newSession(password: string, ttlMs: number): Promise<string> {
  const payload = b64url(new TextEncoder().encode(JSON.stringify({ exp: Date.now() + ttlMs })));
  const sig = await crypto.subtle.sign("HMAC", await hmacKey(password), new TextEncoder().encode(payload));
  return payload + "." + b64url(sig);
}

export async function checkSession(password: string, token: string): Promise<boolean> {
  const [payload, sig] = token.split(".");
  if (!payload || !sig) return false;
  let ok = false;
  try {
    ok = await crypto.subtle.verify("HMAC", await hmacKey(password), fromB64url(sig), new TextEncoder().encode(payload));
  } catch {
    return false;
  }
  if (!ok) return false;
  try {
    const { exp } = JSON.parse(new TextDecoder().decode(fromB64url(payload)));
    return typeof exp === "number" && exp > Date.now();
  } catch {
    return false;
  }
}

/** Compares two strings without leaking where they differ. */
export async function sameSecret(a: string, b: string): Promise<boolean> {
  const enc = new TextEncoder();
  const [x, y] = await Promise.all([
    crypto.subtle.digest("SHA-256", enc.encode(a)),
    crypto.subtle.digest("SHA-256", enc.encode(b)),
  ]);
  return crypto.subtle.timingSafeEqual(x, y);
}
