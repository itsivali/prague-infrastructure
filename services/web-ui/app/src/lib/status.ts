import type { Drift, Health, JobState, Service } from "./types";

export type Tone = "ok" | "warn" | "bad" | "active" | "unknown";

// summarize is the one-line verdict at the top of the overview: health
// first, then drift, then stopped services.
export function summarize(
  health: Health | undefined,
  drift: Drift | undefined,
  services: Service[] | undefined,
): { tone: Tone; headline: string } {
  if (!health && !drift && !services) return { tone: "unknown", headline: "Reading prague…" };
  if (health && !health.healthy) {
    const failed = Object.values(health.components ?? {})
      .filter((c) => !c.healthy)
      .map((c) => c.name);
    return { tone: "bad", headline: failed.length ? `Unhealthy: ${failed.join(", ")}` : "Unhealthy" };
  }
  if (drift?.overall_drift) {
    const why = drift.git_drift
      ? "deployed is not main"
      : drift.generation_drift
        ? "generation differs"
        : `services ${(drift.drifted_services ?? []).join(", ")}`.trim();
    return { tone: "warn", headline: `Drift: ${why}` };
  }
  const stopped = (services ?? []).filter((s) => !s.running).map((s) => unitName(s.name));
  if (stopped.length) return { tone: "warn", headline: `Stopped: ${stopped.join(", ")}` };
  return { tone: "ok", headline: "All systems nominal" };
}

export function unitName(unit: string): string {
  return unit.replace(/\.(service|timer)$/, "");
}

export function shortSha(sha: string | undefined): string {
  return sha ? sha.slice(0, 7) : "—";
}

export function relativeTime(iso: string | undefined, now: Date = new Date()): string {
  if (!iso) return "—";
  const t = Date.parse(iso);
  if (Number.isNaN(t) || t <= 0) return "—";
  const s = Math.max(0, Math.round((now.getTime() - t) / 1000));
  if (s < 60) return "just now";
  if (s < 3600) return `${Math.floor(s / 60)} min ago`;
  if (s < 86400) return `${Math.floor(s / 3600)} h ago`;
  return `${Math.floor(s / 86400)} d ago`;
}

export function jobTone(state: JobState): Tone {
  switch (state) {
    case "succeeded":
      return "ok";
    case "failed":
    case "interrupted":
      return "bad";
    default:
      return "active";
  }
}

export function isPIN(v: string): boolean {
  return /^\d{4}$/.test(v);
}

// bytes formats a size as fastfetch does: "3.42 GiB".
export function bytes(n: number | undefined): string {
  if (n === undefined || !Number.isFinite(n)) return "—";
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let i = 0;
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024;
    i++;
  }
  return `${n.toFixed(i >= 3 ? 2 : i === 0 ? 0 : 1)} ${units[i]}`;
}

// percent of a part in a whole, 0–100, rounded.
export function percent(part: number, whole: number): number {
  return whole > 0 ? Math.round((100 * part) / whole) : 0;
}

// duration formats seconds as "3 d 2 h", "4 h 12 m" or "12 m".
export function duration(s: number | undefined): string {
  if (!s || s < 0) return "—";
  const d = Math.floor(s / 86400);
  const h = Math.floor((s % 86400) / 3600);
  const m = Math.floor((s % 3600) / 60);
  if (d) return `${d} d ${h} h`;
  if (h) return `${h} h ${m} m`;
  return `${m} m`;
}

// meterTone colours a usage meter: calm, then warn at 75 %, bad at 90 %.
export function meterTone(pct: number): Tone {
  return pct >= 90 ? "bad" : pct >= 75 ? "warn" : "ok";
}

const DAY_NAMES = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];

// scheduleDays names a schedule's weekdays: "Every day", "Weekdays",
// "Weekends" or the days themselves.
export function scheduleDays(days?: number[]): string {
  const d = [...new Set(days ?? [])].sort();
  if (d.length === 0 || d.length === 7) return "Every day";
  if (d.join() === "1,2,3,4,5") return "Weekdays";
  if (d.join() === "0,6") return "Weekends";
  return d.map((n) => DAY_NAMES[n]).join(" ");
}

// nextRun is a future time as "today 23:00", "tomorrow 07:00" or "Fri 07:00".
export function nextRun(iso: string | undefined, now: Date = new Date()): string {
  if (!iso) return "—";
  const t = new Date(iso);
  if (Number.isNaN(t.getTime())) return "—";
  const hm = t.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false });
  const day = (x: Date) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime();
  const diff = Math.round((day(t) - day(now)) / 86_400_000);
  if (diff === 0) return `today ${hm}`;
  if (diff === 1) return `tomorrow ${hm}`;
  return `${DAY_NAMES[t.getDay()]} ${hm}`;
}
