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
