# License server

A Cloudflare Worker that activates Skillshare Offline with license keys and
counts downloads against each license's limit. It serves an admin dashboard
(React) where you create keys and manage licenses and devices. The data is
kept in a D1 database.

```
license-server/
├── src/              the Worker: client API, admin API
├── dashboard/        the admin dashboard (React + Vite, built with Preact), into dist/
├── migrations/       the D1 schema
└── scripts/keygen.mjs  makes the signing key pair
```

## What a license is

| Setting       | Choices                                                        |
|---------------|----------------------------------------------------------------|
| Validity      | daily, weekly, monthly, yearly, lifetime, or a custom number of days |
| Clock starts  | at the first activation (default), or when the key is created |
| Download limit | N classes per day / week / month / year / in total, or unlimited |
| Devices       | how many computers can be active on the key at once            |

A "download" is one class. The same class counts once per period, so pausing,
resuming or retrying it doesn't use up the limit. Periods follow UTC: days
start at midnight UTC, weeks on Monday.

From the dashboard you can create keys (up to 100 at a time), edit a plan,
suspend or resume a license, revoke it, extend it, reset its usage for the
current period, delete it, and see every device with its name, OS, app
version, IP, country and when it was last seen. A device can be revoked
(blocked from that key) or removed (its slot is freed and it may activate
again).

## How the app is kept honest

- **Signed answers.** The server signs every answer with an Ed25519 private
  key. The app has only the public key, so it can check an answer but can't
  forge one, and a fake server can't stand in for this one.
- **No replays.** The app sends a random nonce with each request, and the
  signed answer must repeat it. An answer recorded earlier is refused.
- **Bound to the computer.** The device ID is a hash of the machine's own ID
  (Windows `MachineGuid`, Linux `/etc/machine-id`, macOS hardware UUID). A
  token names the device it was issued for, so copying the activation file
  to another computer doesn't work.
- **The server counts.** Before each class the app asks the server to count
  it. The server refuses the class past the limit, in a single SQL statement,
  so parallel requests can't slip past. The app keeps no count of its own
  that could be edited.
- **Short-lived tokens.** A token is good for `TOKEN_TTL_HOURS` (24 by
  default) and never past the license's expiry. The app checks in at start
  and every hour after, so a suspended or revoked license stops it soon. A
  clock turned back is noticed.
- **Throttling.** After 20 failed activations from one IP in 15 minutes,
  that IP is refused for a while. After 10 failed dashboard sign-ins, the
  same.

Know the limits: the app runs on the user's computer, and someone who
patches the program itself can remove any check in it. That holds for every
client-side license scheme. What this setup guarantees is that nobody gets a
working key, more devices or more downloads without the server agreeing. And
**this repository is public**, so anyone can build the app from source with
the checks taken out. If that matters to you, make the repository private
before you sell licenses.

## Setting it up

You need a Cloudflare account and Node 20 or newer.

```bash
cd license-server
npm install
npx wrangler login

# 1. The database. Put the database_id it prints in wrangler.jsonc.
npx wrangler d1 create licenses

# 2. The signing key pair. Keep the private key secret.
npm run keygen

# 3. The Worker's secrets.
npx wrangler secret put SIGNING_KEY       # paste the private key from step 2
npx wrangler secret put ADMIN_PASSWORD    # the dashboard password, 8+ characters

# 4. Build the dashboard, set up the tables, deploy.
npm run deploy
```

Wrangler prints the Worker's address, e.g.
`https://skillshare-offline-licenses.<you>.workers.dev`. Open it to reach the
dashboard.

Then build the app against it. In GitHub, under *Settings → Secrets and
variables → Actions → Variables*, add:

| Variable             | Value                                  |
|----------------------|----------------------------------------|
| `LICENSE_SERVER_URL` | the Worker's address, no trailing slash |
| `LICENSE_PUBLIC_KEY` | the public key from step 2             |

Releases refuse to build without them. Local builds take them the same way:

```bash
make build LICENSE_SERVER_URL=https://… LICENSE_PUBLIC_KEY=…
```

A build without them can't be activated, so it can't download anything.

### Locking the dashboard down further

The dashboard has a password and sessions last 12 hours. For more, put
[Cloudflare Access](https://developers.cloudflare.com/cloudflare-one/policies/access/)
in front of the Worker for the paths `/` and `/api/admin/*` (leave `/api/v1/*`
open, the app uses it).

## Developing

```bash
cp .dev.vars.example .dev.vars   # then fill in SIGNING_KEY from `npm run keygen`
npm run db:migrate:local
npm run dev                      # builds the dashboard, serves all on :8787
npm run dev:dashboard            # optional: the dashboard with hot reload on :5173
```

## The app's API

All are `POST` with a JSON body holding `key`, `device_id`, `nonce` and
`app_version`. A good answer is `{ "token": "…" }`; a refusal is
`{ "error": "<code>", "message": "…" }` with a 4xx status.

| Endpoint              | Does                                                   |
|-----------------------|--------------------------------------------------------|
| `/api/v1/activate`    | Activates the device (also takes `device_name`, `os`)  |
| `/api/v1/validate`    | Confirms the license still holds; refreshes the token  |
| `/api/v1/consume`     | Counts a download of `item` (e.g. `class:123`)         |
| `/api/v1/deactivate`  | Frees the device's slot                                |

Error codes: `invalid_key`, `license_expired`, `license_suspended`,
`license_revoked`, `device_revoked`, `device_limit`, `not_activated`,
`quota_exceeded`, `too_many_attempts`.

The token is `base64url(claims) "." base64url(ed25519 signature of the first part)`.
`internal/license` in the app checks it.

## Preact build

The dashboard is written against React, but `vite.config.ts` aliases `react`
and `react-dom` to `preact/compat`. That keeps the built bundle small (about
47 KB instead of 250 KB) without changing any code. To build with real React,
remove the `resolve.alias` block.
