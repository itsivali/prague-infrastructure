// project-site.mjs — the project page (site/, GitHub Pages, issue #158)
//
// The page describes the system and shows prague's live public status
// (issue #157). It is static: no build, no inline script, so its CSP can
// forbid inline code; it may connect only to the status URL, which must be
// the one Nix publishes through Funnel; every local link must exist. The
// status logic is a module with pure functions, tested here without a DOM:
// an unreachable or failing status says "offline", never a stale "healthy".
//
// Usage: node project-site.mjs <site-dir> <expected-status-url>
import { readFileSync, existsSync } from "node:fs";
import { join } from "node:path";
import { pathToFileURL } from "node:url";

const [site, statusURL] = process.argv.slice(2);
if (!site || !statusURL) {
  console.error("usage: node project-site.mjs <site-dir> <status-url>");
  process.exit(2);
}
let fail = 0;
const expect = (desc, ok, extra = "") => {
  console.log((ok ? "ok   - " : "FAIL - ") + desc + (ok ? "" : extra ? ` (${extra})` : ""));
  if (!ok) fail = 1;
};

const html = readFileSync(join(site, "index.html"), "utf8");

// ── The page ───────────────────────────────────────────────────────────
expect("has a title", /<title>[^<]{3,}<\/title>/.test(html));
expect("has a description for link previews", /<meta name="description" content="[^"]{40,}"/.test(html));
expect("has a viewport for phones", /<meta name="viewport"/.test(html));
expect("has no inline script", !/<script(?![^>]*\bsrc=)[^>]*>/.test(html));
expect("has no inline event handlers", !/\son[a-z]+=/i.test(html));
const csp = (html.match(/http-equiv="Content-Security-Policy" content="([^"]+)"/) || [])[1] || "";
expect("declares a CSP", csp !== "");
expect("CSP forbids inline script", /script-src 'self'(;|$)/.test(csp), csp);
const origin = new URL(statusURL).origin;
expect("CSP connects only to the status origin", new RegExp(`connect-src ${origin.replace(/[.]/g, "\\.")}(;|$)`).test(csp), csp);

const local = [...html.matchAll(/\b(?:href|src)="([^"#:]+)(?:#[^"]*)?"/g)].map((m) => m[1]).filter((p) => p && !p.startsWith("//"));
expect("links some local files", local.length >= 2, String(local));
for (const p of local) expect(`local link ${p} exists`, existsSync(join(site, p)));

for (const id of ["status", "architecture", "gitops", "recovery", "control", "security", "observability", "stack"]) {
  expect(`has section #${id}`, html.includes(`id="${id}"`));
}
expect("links the source repository", html.includes("https://github.com/itsivali/prague-infrastructure"));
expect("links back to the portfolio", html.includes("https://ivali.netlify.app"));
expect("says control is private", /tailnet/i.test(html) && /PIN/.test(html));

// ── The status logic ───────────────────────────────────────────────────
const js = readFileSync(join(site, "status.js"), "utf8");
expect("status.js reads the published status URL", js.includes(`"${statusURL}"`), statusURL);
const m = await import(pathToFileURL(join(site, "status.js")).href);

expect("formatUptime minutes", m.formatUptime(59 * 60) === "59m");
expect("formatUptime hours", m.formatUptime(5400) === "1h 30m");
expect("formatUptime days", m.formatUptime(3 * 86400 + 7200) === "3d 2h");

const healthy = m.summarize({
  status: "healthy",
  healthy: true,
  generation: 55,
  commit: "a76d8be",
  uptime_seconds: 5400,
  checked_at: "2026-12-28T18:00:00Z",
  checks: [
    { name: "disk", healthy: true },
    { name: "grafana", healthy: true },
  ],
});
expect("healthy: state", healthy.state === "healthy");
expect("healthy: label", healthy.label === "All systems healthy", healthy.label);
expect("healthy: passed count", healthy.passed === 2 && healthy.total === 2);
expect("healthy: generation and commit", healthy.generation === "55" && healthy.commit === "a76d8be");
expect("healthy: commit links the source", healthy.commitURL === "https://github.com/itsivali/prague-infrastructure/commit/a76d8be");

const degraded = m.summarize({
  status: "degraded",
  healthy: false,
  generation: 55,
  commit: "a76d8be",
  checks: [
    { name: "disk", healthy: false },
    { name: "network", healthy: true },
  ],
});
expect("degraded: state", degraded.state === "degraded");
expect("degraded: names the failing check", degraded.label.includes("disk"), degraded.label);

for (const [desc, input] of [
  ["null", null],
  ["unknown", { status: "unknown", checks: [] }],
  ["garbage", { status: "<img src=x>" }],
]) {
  const s = m.summarize(input);
  expect(`${desc}: offline`, s.state === "offline", s.state);
}
expect("a commit that is not a hash is not linked", m.summarize({ status: "healthy", healthy: true, commit: "javascript:x", checks: [] }).commitURL === "");

process.exit(fail);
