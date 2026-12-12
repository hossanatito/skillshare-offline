import type { DurationType, License, QuotaPeriod } from "./api";

export const PLAN_LABEL: Record<DurationType, string> = {
  lifetime: "Lifetime",
  daily: "Daily",
  weekly: "Weekly",
  monthly: "Monthly",
  yearly: "Yearly",
  custom: "Custom",
};

export const PERIOD_LABEL: Record<QuotaPeriod, string> = {
  day: "per day",
  week: "per week",
  month: "per month",
  year: "per year",
  total: "in total",
};

export function planText(l: Pick<License, "duration_type" | "duration_days">): string {
  return l.duration_type === "custom" ? `${l.duration_days} days` : PLAN_LABEL[l.duration_type];
}

export function quotaText(limit: number | null, period: QuotaPeriod): string {
  return limit === null ? "Unlimited" : `${limit} ${PERIOD_LABEL[period]}`;
}

const dateFmt = new Intl.DateTimeFormat(undefined, { dateStyle: "medium" });
const dateTimeFmt = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" });

export const date = (ms: number) => dateFmt.format(ms);
export const dateTime = (ms: number) => dateTimeFmt.format(ms);

export function relative(ms: number, now = Date.now()): string {
  const diff = ms - now;
  const abs = Math.abs(diff);
  const units: [Intl.RelativeTimeFormatUnit, number][] = [
    ["year", 365 * 864e5],
    ["month", 30 * 864e5],
    ["day", 864e5],
    ["hour", 36e5],
    ["minute", 6e4],
  ];
  const rtf = new Intl.RelativeTimeFormat(undefined, { numeric: "auto" });
  for (const [unit, size] of units) {
    if (abs >= size) return rtf.format(Math.round(diff / size), unit);
  }
  return "just now";
}

export function expiryText(l: License): string {
  if (l.expires_at !== null) return date(l.expires_at);
  if (l.duration_type === "lifetime") return "Never";
  return "On activation";
}

export const EVENT_LABEL: Record<string, string> = {
  created: "License created",
  activate: "Activated",
  reactivate: "Re-activated",
  deactivate: "Deactivated by user",
  download: "Download",
  quota_exceeded: "Limit reached",
  device_limit: "Device limit hit",
  device_revoked: "Device revoked",
  device_restored: "Device restored",
  device_removed: "Device removed",
  status: "Status changed",
  updated: "Plan updated",
  extended: "Extended",
  usage_reset: "Usage reset",
  deleted: "License deleted",
  admin_login: "Admin signed in",
  admin_login_failed: "Failed admin sign-in",
};

export const EVENT_TONE: Record<string, "good" | "bad" | "warn" | "plain"> = {
  activate: "good",
  reactivate: "good",
  download: "plain",
  quota_exceeded: "warn",
  device_limit: "warn",
  device_revoked: "bad",
  deleted: "bad",
  admin_login_failed: "bad",
};
