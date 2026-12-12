import type { DurationType, QuotaPeriod } from "./api";
import { Segmented } from "./ui";

export interface PlanState {
  customer: string;
  email: string;
  notes: string;
  duration_type: DurationType;
  duration_days: string;
  starts_on: "activation" | "creation";
  unlimited: boolean;
  quota_limit: string;
  quota_period: QuotaPeriod;
  max_devices: string;
}

export const defaultPlan: PlanState = {
  customer: "",
  email: "",
  notes: "",
  duration_type: "monthly",
  duration_days: "90",
  starts_on: "activation",
  unlimited: false,
  quota_limit: "10",
  quota_period: "day",
  max_devices: "1",
};

/** The form's state as the API takes it. */
export function planInput(p: PlanState) {
  return {
    customer: p.customer,
    email: p.email,
    notes: p.notes,
    duration_type: p.duration_type,
    duration_days: p.duration_type === "custom" ? Number(p.duration_days) : null,
    starts_on: p.starts_on,
    quota_limit: p.unlimited ? null : Number(p.quota_limit),
    quota_period: p.quota_period,
    max_devices: Number(p.max_devices),
  };
}

const DURATIONS: { value: DurationType; label: string }[] = [
  { value: "daily", label: "Day" },
  { value: "weekly", label: "Week" },
  { value: "monthly", label: "Month" },
  { value: "yearly", label: "Year" },
  { value: "lifetime", label: "Lifetime" },
  { value: "custom", label: "Custom" },
];

const PERIODS: { value: QuotaPeriod; label: string }[] = [
  { value: "day", label: "per day" },
  { value: "week", label: "per week" },
  { value: "month", label: "per month" },
  { value: "year", label: "per year" },
  { value: "total", label: "in total" },
];

export function PlanFields({
  plan,
  set,
  showStart = true,
}: {
  plan: PlanState;
  set: (p: Partial<PlanState>) => void;
  showStart?: boolean;
}) {
  return (
    <div className="form">
      <div className="form-row">
        <label className="field">
          <span>Customer</span>
          <input value={plan.customer} onChange={(e) => set({ customer: e.target.value })} placeholder="Name or company" />
        </label>
        <label className="field">
          <span>Email</span>
          <input
            type="email"
            value={plan.email}
            onChange={(e) => set({ email: e.target.value })}
            placeholder="optional"
          />
        </label>
      </div>

      <div className="field">
        <span>Validity</span>
        <Segmented value={plan.duration_type} options={DURATIONS} onChange={(v) => set({ duration_type: v })} />
        {plan.duration_type === "custom" && (
          <div className="inline">
            <input
              className="num-input"
              type="number"
              min={1}
              value={plan.duration_days}
              onChange={(e) => set({ duration_days: e.target.value })}
            />
            <span className="muted">days</span>
          </div>
        )}
      </div>

      {showStart && plan.duration_type !== "lifetime" && (
        <div className="field">
          <span>Clock starts</span>
          <Segmented
            value={plan.starts_on}
            options={[
              { value: "activation", label: "On first activation" },
              { value: "creation", label: "Now" },
            ]}
            onChange={(v) => set({ starts_on: v })}
          />
        </div>
      )}

      <div className="field">
        <span>Download limit</span>
        <div className="inline">
          <label className="check">
            <input type="checkbox" checked={plan.unlimited} onChange={(e) => set({ unlimited: e.target.checked })} />
            Unlimited
          </label>
          {!plan.unlimited && (
            <>
              <input
                className="num-input"
                type="number"
                min={0}
                value={plan.quota_limit}
                onChange={(e) => set({ quota_limit: e.target.value })}
              />
              <span className="muted">classes</span>
              <select value={plan.quota_period} onChange={(e) => set({ quota_period: e.target.value as QuotaPeriod })}>
                {PERIODS.map((p) => (
                  <option key={p.value} value={p.value}>
                    {p.label}
                  </option>
                ))}
              </select>
            </>
          )}
        </div>
        <small className="hint">A class counts once per period, however often it is resumed or retried.</small>
      </div>

      <label className="field">
        <span>Devices</span>
        <div className="inline">
          <input
            className="num-input"
            type="number"
            min={1}
            value={plan.max_devices}
            onChange={(e) => set({ max_devices: e.target.value })}
          />
          <span className="muted">computers can be active at once</span>
        </div>
      </label>

      <label className="field">
        <span>Notes</span>
        <textarea rows={2} value={plan.notes} onChange={(e) => set({ notes: e.target.value })} placeholder="Only you see these" />
      </label>
    </div>
  );
}
