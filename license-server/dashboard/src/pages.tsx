import { useCallback, useEffect, useMemo, useState } from "react";
import { type Device, type Event, type License, type Stats, api } from "./api";
import { CreateLicense } from "./CreateLicense";
import { EVENT_LABEL, EVENT_TONE, dateTime, expiryText, planText, relative } from "./format";
import { LicenseDrawer } from "./LicenseDrawer";
import { CopyButton, Empty, Icon, Meter, Segmented, StatusBadge, useUi } from "./ui";

function useLoad<T>(fn: () => Promise<T>, deps: unknown[]) {
  const [data, setData] = useState<T | null>(null);
  const [error, setError] = useState("");
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const load = useCallback(() => fn().then(setData, (e) => setError(e.message)), deps);
  useEffect(() => {
    load();
  }, [load]);
  return { data, error, reload: load };
}

function useDebounced<T>(value: T, ms = 250): T {
  const [v, setV] = useState(value);
  useEffect(() => {
    const t = setTimeout(() => setV(value), ms);
    return () => clearTimeout(t);
  }, [value, ms]);
  return v;
}

function PageHead({ title, sub, children }: { title: string; sub?: string; children?: React.ReactNode }) {
  return (
    <header className="page-head">
      <div>
        <h1>{title}</h1>
        {sub && <p className="muted">{sub}</p>}
      </div>
      {children && <div className="page-actions">{children}</div>}
    </header>
  );
}

// ---- overview ----

export function Overview({ go }: { go: (page: string) => void }) {
  const stats = useLoad(api.stats, []);
  const events = useLoad(() => api.events(12), []);
  const s = stats.data;

  const days = useMemo(() => {
    const out: { day: string; n: number }[] = [];
    const byDay = new Map((s?.daily ?? []).map((d) => [d.day, d.n]));
    for (let i = 13; i >= 0; i--) {
      const day = new Date(Date.now() - i * 864e5).toISOString().slice(0, 10);
      out.push({ day, n: byDay.get(day) ?? 0 });
    }
    return out;
  }, [s]);
  const max = Math.max(1, ...days.map((d) => d.n));

  return (
    <>
      <PageHead title="Overview" sub="Your licenses at a glance." />
      {stats.error && <p className="error">{stats.error}</p>}
      <div className="stats">
        <Stat label="Active licenses" value={s?.active} hint={s ? `${s.total} total · ${s.unused} not activated` : ""} />
        <Stat label="Active devices" value={s?.devices} hint={s ? `${s.devices_today} seen today` : ""} />
        <Stat label="Downloads today" value={s?.downloads_today} hint={s ? `${s.downloads_week} this week` : ""} />
        <Stat label="Expired or disabled" value={s ? s.expired + s.disabled : undefined} hint={s ? `${s.expired} expired · ${s.disabled} disabled` : ""} />
      </div>

      <div className="grid-2">
        <section className="card">
          <div className="card-head">
            <h2>Downloads</h2>
            <span className="muted">Last 14 days</span>
          </div>
          <div className="bars" role="img" aria-label="Downloads per day over the last 14 days">
            {days.map((d) => (
              <div key={d.day} className="bar" title={`${d.day}: ${d.n}`}>
                <div style={{ height: `${(d.n / max) * 100}%` }} />
              </div>
            ))}
          </div>
          <div className="bars-axis muted">
            <span>{days[0]?.day.slice(5)}</span>
            <span>Today</span>
          </div>
        </section>

        <section className="card">
          <div className="card-head">
            <h2>Recent activity</h2>
            <button type="button" className="btn btn-ghost btn-small" onClick={() => go("activity")}>
              View all
            </button>
          </div>
          <EventList events={events.data?.events ?? []} compact />
        </section>
      </div>
    </>
  );
}

function Stat({ label, value, hint }: { label: string; value?: number; hint?: string }) {
  return (
    <div className="stat">
      <span className="muted">{label}</span>
      <strong>{value ?? "–"}</strong>
      <small className="muted">{hint || " "}</small>
    </div>
  );
}

// ---- licenses ----

const FILTERS = [
  { value: "", label: "All" },
  { value: "active", label: "Active" },
  { value: "unused", label: "Not activated" },
  { value: "expired", label: "Expired" },
  { value: "suspended", label: "Suspended" },
  { value: "revoked", label: "Revoked" },
];

export function Licenses() {
  const [q, setQ] = useState("");
  const [status, setStatus] = useState("");
  const [creating, setCreating] = useState(false);
  const [open, setOpen] = useState<string | null>(null);
  const dq = useDebounced(q);
  const { data, error, reload } = useLoad(() => api.licenses(dq, status), [dq, status]);
  const list: License[] = data?.licenses ?? [];

  return (
    <>
      <PageHead title="Licenses" sub="Create keys, set their limits, and manage who uses them.">
        <button type="button" className="btn btn-primary" onClick={() => setCreating(true)}>
          <Icon name="plus" size={14} /> New license
        </button>
      </PageHead>

      <div className="toolbar">
        <div className="search">
          <Icon name="search" size={14} />
          <input value={q} onChange={(e) => setQ(e.target.value)} placeholder="Search key, customer, email, notes" />
        </div>
        <Segmented value={status} options={FILTERS} onChange={setStatus} />
      </div>

      {error && <p className="error">{error}</p>}
      <div className="table-wrap">
        <table className="table">
          <thead>
            <tr>
              <th>Key</th>
              <th>Customer</th>
              <th>Plan</th>
              <th>Expires</th>
              <th>Usage</th>
              <th>Devices</th>
              <th>Status</th>
            </tr>
          </thead>
          <tbody>
            {list.map((l) => (
              <tr key={l.id} onClick={() => setOpen(l.id)} className="clickable">
                <td>
                  <span className="key-cell">
                    <code>{l.key}</code>
                    <CopyButton text={l.key} />
                  </span>
                </td>
                <td>
                  <div>{l.customer || <span className="faint">—</span>}</div>
                  {l.email && <small className="muted">{l.email}</small>}
                </td>
                <td>{planText(l)}</td>
                <td>
                  <span className={l.display_status === "expired" ? "text-bad" : ""}>{expiryText(l)}</span>
                </td>
                <td>
                  <Meter used={l.used ?? 0} limit={l.quota_limit} />
                  <small className="muted">{l.quota_limit === null ? "" : `per ${l.quota_period === "total" ? "license" : l.quota_period}`}</small>
                </td>
                <td className="num">
                  {l.devices ?? 0}/{l.max_devices}
                </td>
                <td>
                  <StatusBadge status={l.activated_at === null && l.display_status === "active" ? "unused" : l.display_status} />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        {data && list.length === 0 && (
          <Empty title={q || status ? "No license matches" : "No licenses yet"}>
            {q || status ? "Try another search or filter." : "Create your first license key to get started."}
          </Empty>
        )}
      </div>

      {creating && <CreateLicense onClose={() => setCreating(false)} onCreated={reload} />}
      {open && <LicenseDrawer id={open} onClose={() => setOpen(null)} onChanged={reload} />}
    </>
  );
}

// ---- devices ----

export function Devices() {
  const [q, setQ] = useState("");
  const [open, setOpen] = useState<string | null>(null);
  const dq = useDebounced(q);
  const { data, error, reload } = useLoad(() => api.devices(dq), [dq]);
  const { toast } = useUi();
  const list: Device[] = data?.devices ?? [];

  async function act(fn: () => Promise<unknown>, msg: string) {
    try {
      await fn();
      toast(msg);
      reload();
    } catch (e) {
      toast((e as Error).message, "bad");
    }
  }

  return (
    <>
      <PageHead title="Devices" sub="Every computer that activated a license." />
      <div className="toolbar">
        <div className="search">
          <Icon name="search" size={14} />
          <input value={q} onChange={(e) => setQ(e.target.value)} placeholder="Search name, OS, IP, key, customer" />
        </div>
      </div>
      {error && <p className="error">{error}</p>}
      <div className="table-wrap">
        <table className="table">
          <thead>
            <tr>
              <th>Device</th>
              <th>License</th>
              <th>Version</th>
              <th>Location</th>
              <th>Last seen</th>
              <th>Status</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {list.map((d) => (
              <tr key={d.id} className={d.status === "revoked" ? "dim" : ""}>
                <td>
                  <div>{d.name || "Unnamed device"}</div>
                  <small className="muted">
                    {d.os} · <code>{d.device_id.slice(0, 12)}</code>
                  </small>
                </td>
                <td>
                  <button type="button" className="link" onClick={() => setOpen(d.license_id)}>
                    <code>{d.license_key}</code>
                  </button>
                  {d.customer && <small className="muted block">{d.customer}</small>}
                </td>
                <td>{d.app_version || "—"}</td>
                <td>
                  <div>{d.ip || "—"}</div>
                  {d.country && <small className="muted">{d.country}</small>}
                </td>
                <td title={dateTime(d.last_seen)}>{relative(d.last_seen)}</td>
                <td>
                  <StatusBadge status={d.status} />
                </td>
                <td className="row-actions">
                  {d.status === "active" ? (
                    <button type="button" className="btn btn-small" onClick={() => act(() => api.setDevice(d.id, "revoked"), "Device revoked")}>
                      Revoke
                    </button>
                  ) : (
                    <button type="button" className="btn btn-small" onClick={() => act(() => api.setDevice(d.id, "active"), "Device restored")}>
                      Restore
                    </button>
                  )}
                  <button type="button" className="btn btn-small btn-danger-ghost" onClick={() => act(() => api.removeDevice(d.id), "Device removed")}>
                    Remove
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        {data && list.length === 0 && <Empty title={q ? "No device matches" : "No devices yet"}>Devices show up here once a license is activated.</Empty>}
      </div>
      {open && <LicenseDrawer id={open} onClose={() => setOpen(null)} onChanged={reload} />}
    </>
  );
}

// ---- activity ----

export function Activity() {
  const { data, error, reload } = useLoad(() => api.events(200), []);
  return (
    <>
      <PageHead title="Activity" sub="The last 200 things that happened.">
        <button type="button" className="btn" onClick={reload}>
          <Icon name="refresh" size={14} /> Refresh
        </button>
      </PageHead>
      {error && <p className="error">{error}</p>}
      <section className="card">
        <EventList events={data?.events ?? []} />
      </section>
    </>
  );
}

function EventList({ events, compact }: { events: Event[]; compact?: boolean }) {
  if (events.length === 0) return <p className="muted pad">Nothing yet.</p>;
  return (
    <ul className={`timeline ${compact ? "compact" : ""}`}>
      {events.map((e) => (
        <li key={e.id} className={`tone-${EVENT_TONE[e.type] ?? "plain"}`}>
          <span className="dot" />
          <div className="grow">
            <div>
              {EVENT_LABEL[e.type] ?? e.type}
              {e.detail && <span className="muted"> · {e.detail}</span>}
            </div>
            <small className="muted">
              {e.customer || e.license_key ? `${e.customer || e.license_key} · ` : ""}
              {e.ip}
            </small>
          </div>
          <small className="muted nowrap" title={dateTime(e.created_at)}>
            {relative(e.created_at)}
          </small>
        </li>
      ))}
    </ul>
  );
}
