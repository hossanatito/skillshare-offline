import { useCallback, useEffect, useState } from "react";
import { type LicenseDetail, api } from "./api";
import { EVENT_LABEL, EVENT_TONE, dateTime, expiryText, planText, quotaText, relative } from "./format";
import { PlanFields, type PlanState, planInput } from "./PlanFields";
import { CopyButton, Drawer, Icon, Meter, StatusBadge, useUi } from "./ui";

function toPlan(d: LicenseDetail): PlanState {
  const l = d.license;
  return {
    customer: l.customer,
    email: l.email,
    notes: l.notes,
    duration_type: l.duration_type,
    duration_days: String(l.duration_days ?? 30),
    starts_on: l.starts_on,
    unlimited: l.quota_limit === null,
    quota_limit: String(l.quota_limit ?? 10),
    quota_period: l.quota_period,
    max_devices: String(l.max_devices),
  };
}

export function LicenseDrawer({ id, onClose, onChanged }: { id: string; onClose: () => void; onChanged: () => void }) {
  const [d, setD] = useState<LicenseDetail | null>(null);
  const [edit, setEdit] = useState<PlanState | null>(null);
  const [tab, setTab] = useState<"devices" | "downloads" | "activity">("devices");
  const [error, setError] = useState("");
  const { confirm, toast } = useUi();

  const load = useCallback(() => api.license(id).then(setD, (e) => setError(e.message)), [id]);
  useEffect(() => {
    load();
  }, [load]);

  async function run(fn: () => Promise<unknown>, done: string) {
    try {
      const res = await fn();
      if (res && typeof res === "object" && "license" in res) setD(res as LicenseDetail);
      else await load();
      onChanged();
      toast(done);
    } catch (e) {
      toast((e as Error).message, "bad");
    }
  }

  if (!d) {
    return (
      <Drawer onClose={onClose}>
        <div className="drawer-loading">{error || "Loading…"}</div>
      </Drawer>
    );
  }
  const l = d.license;
  const q = d.quota;
  const deviceName = (deviceId: string) => d.devices.find((x) => x.device_id === deviceId)?.name || deviceId.slice(0, 10);

  return (
    <Drawer onClose={onClose}>
      <header className="drawer-head">
        <div>
          <div className="drawer-key">
            <code>{l.key}</code>
            <CopyButton text={l.key} label="Copy key" />
          </div>
          <div className="drawer-sub">
            <StatusBadge status={l.activated_at === null && l.display_status === "active" ? "unused" : l.display_status} />
            <span className="muted">{l.customer || "No customer"}</span>
            {l.email && <span className="muted">· {l.email}</span>}
          </div>
        </div>
        <button type="button" className="btn btn-ghost btn-icon" onClick={onClose} aria-label="Close">
          <Icon name="x" />
        </button>
      </header>

      <div className="drawer-body">
        {edit ? (
          <section className="panel">
            <PlanFields plan={edit} set={(p) => setEdit((s) => (s ? { ...s, ...p } : s))} showStart={l.activated_at === null} />
            <div className="row-end">
              <button type="button" className="btn" onClick={() => setEdit(null)}>
                Cancel
              </button>
              <button
                type="button"
                className="btn btn-primary"
                onClick={() =>
                  run(async () => {
                    const res = await api.update(id, planInput(edit));
                    setEdit(null);
                    return res;
                  }, "License updated")
                }
              >
                Save changes
              </button>
            </div>
          </section>
        ) : (
          <>
            <dl className="facts">
              <div>
                <dt>Plan</dt>
                <dd>{planText(l)}</dd>
              </div>
              <div>
                <dt>Expires</dt>
                <dd>
                  {expiryText(l)}
                  {l.expires_at !== null && <small className="muted"> · {relative(l.expires_at)}</small>}
                </dd>
              </div>
              <div>
                <dt>Download limit</dt>
                <dd>{quotaText(l.quota_limit, l.quota_period)}</dd>
              </div>
              <div>
                <dt>Devices</dt>
                <dd>
                  {d.devices.filter((x) => x.status === "active").length} of {l.max_devices}
                </dd>
              </div>
              <div>
                <dt>Activated</dt>
                <dd>{l.activated_at ? dateTime(l.activated_at) : "Not yet"}</dd>
              </div>
              <div>
                <dt>Created</dt>
                <dd>{dateTime(l.created_at)}</dd>
              </div>
            </dl>

            <section className="panel">
              <div className="panel-head">
                <h3>
                  Usage <span className="muted">· {q.period === "day" ? "today" : q.period === "total" ? "in total" : `this ${q.period}`}</span>
                </h3>
                {q.resets_at && <small className="muted">Resets {relative(q.resets_at)}</small>}
              </div>
              <Meter used={q.used} limit={q.limit} />
            </section>

            {l.notes && <p className="notes">{l.notes}</p>}

            <div className="actions">
              <button type="button" className="btn" onClick={() => setEdit(toPlan(d))}>
                Edit plan
              </button>
              {l.status === "active" ? (
                <button
                  type="button"
                  className="btn"
                  onClick={async () =>
                    (await confirm({
                      title: "Suspend this license?",
                      body: "The app stops working on its devices within the hour, or at once for new downloads. You can resume it later.",
                      action: "Suspend",
                      danger: true,
                    })) && run(() => api.update(id, { status: "suspended" }), "License suspended")
                  }
                >
                  Suspend
                </button>
              ) : (
                <button type="button" className="btn" onClick={() => run(() => api.update(id, { status: "active" }), "License resumed")}>
                  Resume
                </button>
              )}
              {l.duration_type !== "lifetime" && (
                <div className="btn-group">
                  {[7, 30, 365].map((days) => (
                    <button key={days} type="button" className="btn" onClick={() => run(() => api.extend(id, days), `Extended by ${days} days`)}>
                      +{days === 365 ? "1y" : `${days}d`}
                    </button>
                  ))}
                </div>
              )}
              <button
                type="button"
                className="btn"
                disabled={q.used === 0}
                onClick={() => run(() => api.resetUsage(id), "Usage reset")}
              >
                Reset usage
              </button>
              <span className="danger-actions">
              {l.status !== "revoked" && (
                <button
                  type="button"
                  className="btn btn-danger-ghost"
                  onClick={async () =>
                    (await confirm({
                      title: "Revoke this license?",
                      body: "The app stops working on all its devices. Use this for refunds or abuse; a revoked license can still be resumed here.",
                      action: "Revoke",
                      danger: true,
                    })) && run(() => api.update(id, { status: "revoked" }), "License revoked")
                  }
                >
                  Revoke
                </button>
              )}
              <button
                type="button"
                className="btn btn-danger-ghost"
                onClick={async () => {
                  if (
                    await confirm({
                      title: "Delete this license?",
                      body: "The key, its devices and its history are removed. The app stops working on its devices. This can't be undone.",
                      action: "Delete",
                      danger: true,
                    })
                  ) {
                    try {
                      await api.remove(id);
                      toast("License deleted");
                      onChanged();
                      onClose();
                    } catch (e) {
                      toast((e as Error).message, "bad");
                    }
                  }
                }}
              >
                Delete
              </button>
              </span>
            </div>
          </>
        )}

        <nav className="tabs">
          {(["devices", "downloads", "activity"] as const).map((t) => (
            <button key={t} type="button" className={tab === t ? "on" : ""} onClick={() => setTab(t)}>
              {t === "devices" ? `Devices (${d.devices.length})` : t === "downloads" ? "Downloads" : "Activity"}
            </button>
          ))}
        </nav>

        {tab === "devices" &&
          (d.devices.length === 0 ? (
            <p className="muted pad">No device has activated this license yet.</p>
          ) : (
            <ul className="list">
              {d.devices.map((dev) => (
                <li key={dev.id} className={dev.status === "revoked" ? "dim" : ""}>
                  <div className="list-main">
                    <div className="list-title">
                      <Icon name="monitor" size={14} />
                      {dev.name || "Unnamed device"}
                      {dev.status === "revoked" && <StatusBadge status="revoked" />}
                    </div>
                    <div className="list-meta">
                      {[dev.os, dev.app_version && (/^\d/.test(dev.app_version) ? `v${dev.app_version}` : dev.app_version), dev.ip, dev.country].filter(Boolean).join(" · ")}
                    </div>
                    <div className="list-meta">
                      Last seen {relative(dev.last_seen)} · first {dateTime(dev.first_seen)} · <code>{dev.device_id.slice(0, 12)}</code>
                    </div>
                  </div>
                  <div className="list-actions">
                    {dev.status === "active" ? (
                      <button type="button" className="btn btn-small" onClick={() => run(() => api.setDevice(dev.id, "revoked"), "Device revoked")}>
                        Revoke
                      </button>
                    ) : (
                      <button type="button" className="btn btn-small" onClick={() => run(() => api.setDevice(dev.id, "active"), "Device restored")}>
                        Restore
                      </button>
                    )}
                    <button
                      type="button"
                      className="btn btn-small btn-danger-ghost"
                      title="Frees the slot; the device can activate again"
                      onClick={() => run(() => api.removeDevice(dev.id), "Device removed")}
                    >
                      Remove
                    </button>
                  </div>
                </li>
              ))}
            </ul>
          ))}

        {tab === "downloads" &&
          (d.downloads.length === 0 ? (
            <p className="muted pad">Nothing downloaded yet.</p>
          ) : (
            <ul className="list compact">
              {d.downloads.map((x, i) => (
                <li key={i}>
                  <div className="list-main">
                    <div className="list-title">{x.item.replace("class:", "Class ")}</div>
                    <div className="list-meta">{deviceName(x.device_id)}</div>
                  </div>
                  <small className="muted">{dateTime(x.created_at)}</small>
                </li>
              ))}
            </ul>
          ))}

        {tab === "activity" && (
          <ul className="timeline">
            {d.events.map((e) => (
              <li key={e.id} className={`tone-${EVENT_TONE[e.type] ?? "plain"}`}>
                <span className="dot" />
                <div>
                  <div>
                    {EVENT_LABEL[e.type] ?? e.type}
                    {e.detail && <span className="muted"> · {e.detail}</span>}
                  </div>
                  <small className="muted">
                    {dateTime(e.created_at)}
                    {e.ip && ` · ${e.ip}`}
                  </small>
                </div>
              </li>
            ))}
          </ul>
        )}
      </div>
    </Drawer>
  );
}
