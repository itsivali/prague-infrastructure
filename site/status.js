// Live status of prague (issues #157, #158).
//
// prague publishes a read-only summary through Tailscale Funnel: overall
// state, generation, short commit, uptime and each check's pass/fail. It is
// a laptop, so it is often asleep or away: anything but a well-formed
// answer is shown as offline, never as a stale "healthy". Rendering uses
// textContent only.

export const STATUS_URL = "https://prague-status.codlet-trench.ts.net:10000/status";
const REPO = "https://github.com/itsivali/prague-infrastructure";
const REFRESH_MS = 60_000;
const TIMEOUT_MS = 8_000;

export function formatUptime(seconds) {
  const s = Math.max(0, Math.floor(Number(seconds) || 0));
  const d = Math.floor(s / 86400);
  const h = Math.floor((s % 86400) / 3600);
  const m = Math.floor((s % 3600) / 60);
  if (d > 0) return `${d}d ${h}h`;
  if (h > 0) return `${h}h ${m}m`;
  return `${m}m`;
}

const OFFLINE = Object.freeze({
  state: "offline",
  label: "Offline — asleep, off the network, or rebooting",
  generation: "—",
  commit: "—",
  commitURL: "",
  uptime: "—",
  checkedAt: "",
  passed: 0,
  total: 0,
  checks: [],
});

export function summarize(data) {
  if (!data || typeof data !== "object") return OFFLINE;
  if (data.status !== "healthy" && data.status !== "degraded") return OFFLINE;

  const checks = (Array.isArray(data.checks) ? data.checks : [])
    .filter((c) => c && typeof c.name === "string" && /^[a-z0-9_-]{1,40}$/.test(c.name) && typeof c.healthy === "boolean")
    .map((c) => ({ name: c.name, healthy: c.healthy }));
  const failing = checks.filter((c) => !c.healthy).map((c) => c.name);
  const healthy = data.status === "healthy" && data.healthy === true;

  const commit = typeof data.commit === "string" && /^[0-9a-f]{7,40}$/.test(data.commit) ? data.commit : "";
  const gen = Number.isInteger(data.generation) && data.generation > 0 ? String(data.generation) : "—";
  const checked = typeof data.checked_at === "string" && !Number.isNaN(Date.parse(data.checked_at)) ? data.checked_at : "";

  return {
    state: healthy ? "healthy" : "degraded",
    label: healthy ? "All systems healthy" : failing.length ? `Degraded: ${failing.join(", ")}` : "Degraded",
    generation: gen,
    commit: commit || "—",
    commitURL: commit ? `${REPO}/commit/${commit}` : "",
    uptime: data.uptime_seconds ? formatUptime(data.uptime_seconds) : "—",
    checkedAt: checked,
    passed: checks.length - failing.length,
    total: checks.length,
    checks,
  };
}

async function fetchStatus() {
  const ctl = new AbortController();
  const timer = setTimeout(() => ctl.abort(), TIMEOUT_MS);
  try {
    const res = await fetch(STATUS_URL, { cache: "no-store", signal: ctl.signal, credentials: "omit" });
    if (!res.ok) return null;
    return await res.json();
  } catch {
    return null;
  } finally {
    clearTimeout(timer);
  }
}

function text(id, value) {
  const el = document.getElementById(id);
  if (el) el.textContent = value;
}

function render(s) {
  const root = document.getElementById("status-card");
  if (!root) return;
  root.dataset.state = s.state;
  text("status-label", s.label);
  text("status-generation", s.generation);
  text("status-uptime", s.uptime);
  text("status-checks", s.total ? `${s.passed} / ${s.total}` : "—");

  const commit = document.getElementById("status-commit");
  if (commit) {
    commit.textContent = s.commit;
    if (s.commitURL) commit.setAttribute("href", s.commitURL);
    else commit.removeAttribute("href");
  }

  const when = document.getElementById("status-checked");
  if (when) {
    when.textContent = s.checkedAt
      ? `checked ${new Date(s.checkedAt).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}`
      : "no answer from prague";
  }

  const list = document.getElementById("status-list");
  if (list) {
    list.replaceChildren(
      ...s.checks.map((c) => {
        const li = document.createElement("li");
        li.dataset.ok = String(c.healthy);
        li.textContent = c.name;
        return li;
      }),
    );
  }
}

async function refresh() {
  render(summarize(await fetchStatus()));
}

function init() {
  refresh();
  setInterval(() => {
    if (document.visibilityState === "visible") refresh();
  }, REFRESH_MS);
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "visible") refresh();
  });
}

if (typeof document !== "undefined") init();
