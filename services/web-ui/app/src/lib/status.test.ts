import { describe, expect, it } from "vitest";
import { isPIN, jobTone, nextRun, relativeTime, scheduleDays, shortSha, summarize } from "./status";
import type { Drift, Health, Service } from "./types";

const healthy: Health = { healthy: true, status: "healthy", components: {} };
const noDrift: Drift = {
  timestamp: "2026-12-28T10:00:00Z",
  git_desired_commit: "bfb74cde9c295a9188dff2d424c055ce8ae9bad1",
  git_deployed_commit: "bfb74cde9c295a9188dff2d424c055ce8ae9bad1",
  git_drift: false,
  generation_expected: 50,
  generation_active: 50,
  generation_drift: false,
  services_drift: false,
  overall_drift: false,
};
const up: Service[] = [{ name: "tailscaled.service", active: "active", running: true, enabled: true }];

describe("summarize", () => {
  it("is calm when healthy, in sync and every service runs", () => {
    expect(summarize(healthy, noDrift, up)).toEqual({ tone: "ok", headline: "All systems nominal" });
  });

  it("is bad when health fails, naming the failed components", () => {
    const h: Health = {
      healthy: false,
      status: "unhealthy",
      components: {
        disk: { name: "disk", healthy: false, status: "fail" },
        sshd: { name: "sshd", healthy: true, status: "pass" },
      },
    };
    expect(summarize(h, noDrift, up)).toEqual({ tone: "bad", headline: "Unhealthy: disk" });
  });

  it("warns on drift", () => {
    expect(summarize(healthy, { ...noDrift, git_drift: true, overall_drift: true }, up)).toEqual({
      tone: "warn",
      headline: "Drift: deployed is not main",
    });
  });

  it("warns on a stopped service", () => {
    const down: Service[] = [...up, { name: "ntfy-sh.service", active: "failed", running: false, enabled: true }];
    expect(summarize(healthy, noDrift, down)).toEqual({ tone: "warn", headline: "Stopped: ntfy-sh" });
  });

  it("is unknown while nothing has loaded", () => {
    expect(summarize(undefined, undefined, undefined).tone).toBe("unknown");
  });
});

describe("formatting", () => {
  it("shortens commits", () => {
    expect(shortSha("bfb74cde9c295a9188dff2d424c055ce8ae9bad1")).toBe("bfb74cd");
    expect(shortSha("")).toBe("—");
    expect(shortSha(undefined)).toBe("—");
  });

  it("says how long ago", () => {
    const now = new Date("2026-12-28T12:00:00Z");
    expect(relativeTime("2026-12-28T11:59:30Z", now)).toBe("just now");
    expect(relativeTime("2026-12-28T11:55:00Z", now)).toBe("5 min ago");
    expect(relativeTime("2026-12-28T09:00:00Z", now)).toBe("3 h ago");
    expect(relativeTime("2026-12-26T12:00:00Z", now)).toBe("2 d ago");
    expect(relativeTime(undefined, now)).toBe("—");
    expect(relativeTime("0001-01-01T00:00:00Z", now)).toBe("—");
  });

  it("colours jobs by state", () => {
    expect(jobTone("succeeded")).toBe("ok");
    expect(jobTone("failed")).toBe("bad");
    expect(jobTone("interrupted")).toBe("bad");
    expect(jobTone("running")).toBe("active");
    expect(jobTone("queued")).toBe("active");
  });

  it("accepts exactly four digits as a PIN", () => {
    expect(isPIN("4321")).toBe(true);
    expect(isPIN("432")).toBe(false);
    expect(isPIN("43210")).toBe(false);
    expect(isPIN("43a1")).toBe(false);
  });
});

describe("schedules", () => {
  it("names the days", () => {
    expect(scheduleDays()).toBe("Every day");
    expect(scheduleDays([0, 1, 2, 3, 4, 5, 6])).toBe("Every day");
    expect(scheduleDays([5, 1, 2, 3, 4])).toBe("Weekdays");
    expect(scheduleDays([6, 0])).toBe("Weekends");
    expect(scheduleDays([1, 3])).toBe("Mon Wed");
  });
  it("says when the next run is", () => {
    const now = new Date(2026, 11, 31, 20, 0);
    expect(nextRun(new Date(2026, 11, 31, 23, 0).toISOString(), now)).toBe("today 23:00");
    expect(nextRun(new Date(2027, 0, 1, 7, 0).toISOString(), now)).toBe("tomorrow 07:00");
    expect(nextRun(new Date(2027, 0, 3, 9, 5).toISOString(), now)).toBe("Sun 09:05");
    expect(nextRun(undefined, now)).toBe("—");
  });
});

describe("focus choices", () => {
  it("offers iPhone's durations for the time of day", async () => {
    const { focusChoices } = await import("@/components/panels/FocusPanel");
    const morning = focusChoices(new Date(2026, 11, 31, 9, 0)).map((c) => c.label);
    expect(morning).toEqual(["For 1 hour", "Until this evening", "Until I turn it off"]);
    const night = focusChoices(new Date(2026, 11, 31, 21, 0));
    expect(night.map((c) => c.label)).toEqual(["For 1 hour", "Until tomorrow morning", "Until I turn it off"]);
    expect(new Date(night[1].body.until!).getHours()).toBe(7);
    expect(new Date(night[1].body.until!).getDate()).toBe(1);
  });
});
