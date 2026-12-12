// Makes the Ed25519 key pair the server signs license tokens with.
//
//   SIGNING_KEY  (private) goes to the Worker:  npx wrangler secret put SIGNING_KEY
//   PUBLIC KEY   is built into the app:         make build LICENSE_PUBLIC_KEY=...
//
// Keep the private key secret. Anyone who has it can mint licenses.
import { generateKeyPairSync } from "node:crypto";

const { publicKey, privateKey } = generateKeyPairSync("ed25519");
const pkcs8 = privateKey.export({ format: "der", type: "pkcs8" }).toString("base64");
// The raw 32-byte public key is the last 32 bytes of its SPKI encoding.
const raw = publicKey.export({ format: "der", type: "spki" }).subarray(-32).toString("base64");

console.log("SIGNING_KEY (private, for `wrangler secret put SIGNING_KEY`):");
console.log(pkcs8);
console.log();
console.log("LICENSE_PUBLIC_KEY (public, built into the app):");
console.log(raw);
