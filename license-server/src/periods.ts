// Quota periods and license durations, all in UTC.

export type QuotaPeriod = "day" | "week" | "month" | "year" | "total";
export const QUOTA_PERIODS: QuotaPeriod[] = ["day", "week", "month", "year", "total"];

export type DurationType = "lifetime" | "daily" | "weekly" | "monthly" | "yearly" | "custom";
export const DURATION_TYPES: DurationType[] = ["lifetime", "daily", "weekly", "monthly", "yearly", "custom"];

const pad = (n: number) => String(n).padStart(2, "0");
const ymd = (d: Date) => `${d.getUTCFullYear()}-${pad(d.getUTCMonth() + 1)}-${pad(d.getUTCDate())}`;

/** The key of the quota period `now` falls in, and when that period ends. */
export function periodOf(period: QuotaPeriod, now: number): { key: string; resetsAt: number | null } {
  const d = new Date(now);
  const y = d.getUTCFullYear(), m = d.getUTCMonth(), day = d.getUTCDate();
  switch (period) {
    case "day":
      return { key: "d:" + ymd(d), resetsAt: Date.UTC(y, m, day + 1) };
    case "week": {
      // Weeks start on Monday.
      const back = (d.getUTCDay() + 6) % 7;
      const monday = new Date(Date.UTC(y, m, day - back));
      return { key: "w:" + ymd(monday), resetsAt: Date.UTC(y, m, day - back + 7) };
    }
    case "month":
      return { key: `m:${y}-${pad(m + 1)}`, resetsAt: Date.UTC(y, m + 1, 1) };
    case "year":
      return { key: `y:${y}`, resetsAt: Date.UTC(y + 1, 0, 1) };
    case "total":
      return { key: "t", resetsAt: null };
  }
}

/** When a license of this duration, started at `start`, runs out; null = never. */
export function expiryFrom(type: DurationType, days: number | null, start: number): number | null {
  const d = new Date(start);
  switch (type) {
    case "lifetime":
      return null;
    case "daily":
      return start + 86_400_000;
    case "weekly":
      return start + 7 * 86_400_000;
    case "monthly":
      d.setUTCMonth(d.getUTCMonth() + 1);
      return d.getTime();
    case "yearly":
      d.setUTCFullYear(d.getUTCFullYear() + 1);
      return d.getTime();
    case "custom":
      return start + Math.max(1, days ?? 1) * 86_400_000;
  }
}
