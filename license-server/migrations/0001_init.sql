-- Licenses: one row per key the admin generated.
CREATE TABLE licenses (
  id            TEXT PRIMARY KEY,
  key           TEXT NOT NULL UNIQUE,
  customer      TEXT NOT NULL DEFAULT '',
  email         TEXT NOT NULL DEFAULT '',
  notes         TEXT NOT NULL DEFAULT '',
  -- active | suspended | revoked
  status        TEXT NOT NULL DEFAULT 'active',
  -- lifetime | daily | weekly | monthly | yearly | custom
  duration_type TEXT NOT NULL,
  duration_days INTEGER,
  -- activation: the clock starts at the first activation; creation: right away
  starts_on     TEXT NOT NULL DEFAULT 'activation',
  expires_at    INTEGER,            -- ms since epoch; NULL = lifetime or not started
  activated_at  INTEGER,
  -- downloads allowed per quota_period; NULL = unlimited
  quota_limit   INTEGER,
  -- day | week | month | year | total
  quota_period  TEXT NOT NULL DEFAULT 'day',
  max_devices   INTEGER NOT NULL DEFAULT 1,
  created_at    INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL
);
CREATE INDEX licenses_created ON licenses (created_at DESC);

-- Devices that activated a license.
CREATE TABLE devices (
  id          TEXT PRIMARY KEY,
  license_id  TEXT NOT NULL REFERENCES licenses (id) ON DELETE CASCADE,
  device_id   TEXT NOT NULL,       -- the app's hashed machine id
  name        TEXT NOT NULL DEFAULT '',
  os          TEXT NOT NULL DEFAULT '',
  app_version TEXT NOT NULL DEFAULT '',
  ip          TEXT NOT NULL DEFAULT '',
  country     TEXT NOT NULL DEFAULT '',
  -- active | revoked
  status      TEXT NOT NULL DEFAULT 'active',
  first_seen  INTEGER NOT NULL,
  last_seen   INTEGER NOT NULL,
  UNIQUE (license_id, device_id)
);
CREATE INDEX devices_last_seen ON devices (last_seen DESC);

-- One row per download counted against a license's quota. The same class in
-- the same period counts once, so retries and resumes are free.
CREATE TABLE usage (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  license_id  TEXT NOT NULL REFERENCES licenses (id) ON DELETE CASCADE,
  device_id   TEXT NOT NULL,
  item        TEXT NOT NULL,
  period_key  TEXT NOT NULL,
  created_at  INTEGER NOT NULL,
  UNIQUE (license_id, period_key, item)
);
CREATE INDEX usage_license_period ON usage (license_id, period_key);

-- What happened, for the dashboard's activity feed.
CREATE TABLE events (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  license_id  TEXT,
  device_id   TEXT,
  type        TEXT NOT NULL,
  detail      TEXT NOT NULL DEFAULT '',
  ip          TEXT NOT NULL DEFAULT '',
  created_at  INTEGER NOT NULL
);
CREATE INDEX events_created ON events (created_at DESC);
CREATE INDEX events_license ON events (license_id, created_at DESC);

-- Failed admin logins and failed activations, per IP, for throttling.
CREATE TABLE attempts (
  ip          TEXT NOT NULL,
  kind        TEXT NOT NULL,
  created_at  INTEGER NOT NULL
);
CREATE INDEX attempts_ip ON attempts (ip, kind, created_at);
