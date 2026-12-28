import { ArrowUpRight, RefreshCw, RotateCcw, Rocket } from "lucide-react";
import { useState } from "react";
import { ConfirmDialog } from "@/components/ConfirmDialog";
import { JobLog } from "@/components/JobLog";
import { Dot, Empty, Row, Section, Stat } from "@/components/parts";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { api } from "@/lib/api";
import { jobTone, relativeTime, shortSha, summarize, unitName, type Tone } from "@/lib/status";
import type { Deployment, Drift, Generation, Health, Identity, Job, Service } from "@/lib/types";
import { usePoll } from "@/lib/usePoll";

interface Pending {
  title: string;
  description: string;
  action: string;
  danger?: boolean;
  run: (pin: string) => Promise<Job>;
}

const nav = [
  ["overview", "Overview"],
  ["deploy", "Deploy"],
  ["health", "Health"],
  ["services", "Services"],
  ["jobs", "Jobs"],
] as const;

export default function App() {
  const me = usePoll(() => api.get<Identity>("/me"), 60_000);
  const health = usePoll(() => api.get<Health>("/health"), 15_000);
  const drift = usePoll(() => api.get<Drift>("/drift"), 30_000);
  const latest = usePoll(() => api.get<Deployment>("/status"), 15_000);
  const deployments = usePoll(() => api.get<Deployment[]>("/deployments"), 30_000);
  const services = usePoll(() => api.get<Service[]>("/services"), 15_000);
  const jobs = usePoll(() => api.get<Job[]>("/jobs"), 5_000);
  const generations = usePoll(() => api.get<Generation[]>("/generations"), 60_000);

  const [pending, setPending] = useState<Pending>();
  const [openJob, setOpenJob] = useState<string>();

  if (me.error?.status === 401) return <NotOperator />;

  const role = me.data?.role;
  const isAdmin = role === "admin";
  const canRestart = role === "admin" || role === "operator";
  const verdict = summarize(health.data, drift.data, services.data);
  const reachable = !(me.error?.code === "network" || health.error?.code === "network");
  const running = (jobs.data ?? []).find((j) => j.state === "running" || j.state === "queued");

  function confirm(p: Pending) {
    setPending(p);
  }
  async function launch(run: (pin: string) => Promise<Job>, pin: string) {
    const job = await run(pin);
    void jobs.refresh();
    setOpenJob(job.id);
  }

  const words = verdict.headline.split(" ");
  const accent = words.pop();

  return (
    <div className="grain min-h-dvh">
      <div className="mx-auto max-w-3xl px-4 pb-32 pt-[max(1.25rem,env(safe-area-inset-top))] sm:px-8">
        <header className="flex items-center justify-between py-4">
          <div className="flex items-center gap-3">
            <Dot tone={reachable ? verdict.tone : "bad"} pulse />
            <span className="font-display text-2xl italic text-ink">prague</span>
          </div>
          <p className="eyebrow">{me.data ? `${me.data.name} · ${me.data.role}` : "…"}</p>
        </header>

        {/* 01 — the verdict */}
        <section id="overview" className="animate-rise pb-12 pt-10 sm:pt-16">
          <p className="eyebrow">01 — Control plane</p>
          <h1 className="mt-5 font-display text-[3.4rem] font-normal leading-[0.95] text-ink sm:text-7xl">
            {reachable ? words.join(" ") : "prague is"}{" "}
            <em className={verdictColour(reachable ? verdict.tone : "bad")}>{reachable ? accent : "unreachable"}</em>
          </h1>
          <p className="mt-6 max-w-md text-[0.95rem] leading-relaxed text-muted">
            {reachable
              ? `Generation ${drift.data?.generation_active ?? "—"} on ${shortSha(drift.data?.git_deployed_commit)}, deployed ${relativeTime(latest.data?.timestamp)}.`
              : "The control plane did not answer. Check that Tailscale is connected on this phone."}
          </p>

          <div className="mt-10 grid grid-cols-2 gap-x-4 gap-y-8 sm:grid-cols-4">
            <Stat label="Generation" value={drift.data?.generation_active ?? <Skeleton className="h-8 w-12" />} hint={drift.data?.generation_drift ? `expected ${drift.data.generation_expected}` : "in sync"} />
            <Stat label="Commit" value={<span className="font-mono text-xl">{shortSha(drift.data?.git_deployed_commit)}</span>} hint={drift.data?.git_drift ? `main is ${shortSha(drift.data.git_desired_commit)}` : "matches main"} />
            <Stat label="Uptime" value={health.data?.uptime ? shortUptime(health.data.uptime) : "—"} hint="since boot" />
            <Stat label="Checks" value={countChecks(health.data)} hint="components healthy" />
          </div>
        </section>

        <div className="space-y-14">
          {/* 02 — deploy */}
          <Section id="deploy" index={2} eyebrow="Deploy" title="Ship and recover">
            <Card>
              <div className="flex items-start justify-between gap-4">
                <div>
                  <p className="eyebrow">Latest deployment</p>
                  <p className="mt-3 font-display text-2xl text-ink">
                    {latest.data ? `Generation ${latest.data.generation}` : "—"}
                  </p>
                  <p className="mt-1 text-sm text-muted">
                    {latest.data
                      ? `${shortSha(latest.data.commit_sha)} · ${latest.data.actor || latest.data.source} · ${relativeTime(latest.data.timestamp)}${latest.data.duration ? ` · ${latest.data.duration}` : ""}`
                      : "No deployment recorded yet."}
                  </p>
                </div>
                {latest.data && <Badge tone={deployTone(latest.data.status)}>{latest.data.status || latest.data.state}</Badge>}
              </div>
              {latest.data?.error && <p className="mt-4 text-sm text-bad">{latest.data.error}</p>}
              <div className="mt-6 flex flex-wrap gap-3">
                <Button
                  disabled={!isAdmin || !!running}
                  onClick={() =>
                    confirm({
                      title: "Deploy main",
                      description: "Fetches main, builds it and switches prague to the new generation. Health is checked afterwards; a failure rolls back.",
                      action: "Deploy",
                      run: (pin) => api.post<Job>("/deployments", {}, pin),
                    })
                  }
                >
                  <Rocket /> Deploy main
                </Button>
                <Button
                  variant="danger"
                  disabled={!isAdmin || !!running}
                  onClick={() =>
                    confirm({
                      title: "Roll back",
                      description: "Switches prague to the newest generation older than the running one.",
                      action: "Roll back",
                      danger: true,
                      run: (pin) => api.post<Job>("/rollbacks", {}, pin),
                    })
                  }
                >
                  <RotateCcw /> Roll back
                </Button>
              </div>
              {running && (
                <button onClick={() => setOpenJob(running.id)} className="mt-5 flex items-center gap-2 text-sm text-gold-soft">
                  <Dot tone="active" pulse /> A {running.kind} is {running.state} — follow it <ArrowUpRight className="size-4" />
                </button>
              )}
              {!isAdmin && role && <p className="mt-5 text-xs text-muted">Deploys and rollbacks need the admin role.</p>}
            </Card>

            <div className="mt-8">
              <p className="eyebrow">Generations</p>
              <div className="mt-3">
                {(generations.data ?? []).slice(0, 6).map((g) => (
                  <Row key={g.number}>
                    <Dot tone={g.active ? "ok" : "unknown"} />
                    <span className="font-display text-xl text-ink">{g.number}</span>
                    <span className="flex-1 truncate text-xs text-muted">
                      {relativeTime(g.date)}
                      {g.kernel ? ` · Linux ${g.kernel}` : ""}
                    </span>
                    {g.active ? (
                      <Badge tone="ok">running</Badge>
                    ) : (
                      isAdmin && (
                        <Button
                          size="sm"
                          variant="ghost"
                          disabled={!!running}
                          onClick={() =>
                            confirm({
                              title: `Return to ${g.number}`,
                              description: `Switches prague to generation ${g.number}, built ${relativeTime(g.date)}.`,
                              action: "Roll back",
                              danger: true,
                              run: (pin) => api.post<Job>("/rollbacks", { generation: g.number }, pin),
                            })
                          }
                        >
                          Return
                        </Button>
                      )
                    )}
                  </Row>
                ))}
                {generations.data?.length === 0 && <Empty>No generations listed.</Empty>}
              </div>
            </div>

            <div className="mt-8">
              <p className="eyebrow">History</p>
              <div className="mt-3">
                {(deployments.data ?? []).slice(0, 6).map((d) => (
                  <Row key={d.id}>
                    <Dot tone={deployTone(d.status)} />
                    <span className="font-mono text-xs text-ink">{shortSha(d.commit_sha)}</span>
                    <span className="flex-1 truncate text-xs text-muted">
                      gen {d.generation} · {d.actor || d.source}
                    </span>
                    <span className="text-xs text-muted">{relativeTime(d.timestamp)}</span>
                  </Row>
                ))}
                {deployments.data?.length === 0 && <Empty>No deployments yet.</Empty>}
              </div>
            </div>
          </Section>

          {/* 03 — health */}
          <Section
            id="health"
            index={3}
            eyebrow="Health"
            title="Every check, honestly"
            aside={<Badge tone={health.data ? (health.data.healthy ? "ok" : "bad") : "unknown"}>{health.data?.status ?? "…"}</Badge>}
          >
            <div className="grid gap-x-8 sm:grid-cols-2">
              {Object.values(health.data?.components ?? {}).map((c) => (
                <Row key={c.name}>
                  <Dot tone={c.healthy ? "ok" : "bad"} />
                  <span className="flex-1 text-sm text-ink">{c.name}</span>
                  <span className="max-w-[55%] truncate text-right text-xs text-muted">{c.message || c.status}</span>
                </Row>
              ))}
            </div>
            {drift.data?.overall_drift && (
              <Card className="mt-6 border-warn/30">
                <p className="eyebrow text-warn">Drift</p>
                <p className="mt-2 text-sm text-ink">
                  {drift.data.git_drift && `Deployed ${shortSha(drift.data.git_deployed_commit)}, main is ${shortSha(drift.data.git_desired_commit)}. `}
                  {drift.data.generation_drift && `Generation ${drift.data.generation_active}, expected ${drift.data.generation_expected}. `}
                  {drift.data.services_drift && `Services: ${(drift.data.drifted_services ?? []).join(", ")}.`}
                </p>
              </Card>
            )}
          </Section>

          {/* 04 — services */}
          <Section id="services" index={4} eyebrow="Services" title="What keeps it running">
            {(services.data ?? []).map((s) => (
              <Row key={s.name}>
                <Dot tone={s.running ? "ok" : s.active === "failed" ? "bad" : "warn"} />
                <span className="flex-1 truncate text-sm text-ink">{unitName(s.name)}</span>
                <span className="text-xs text-muted">{s.sub_state || s.active}</span>
                {canRestart && (
                  <Button
                    size="icon"
                    variant="ghost"
                    aria-label={`Restart ${unitName(s.name)}`}
                    disabled={!!running}
                    onClick={() =>
                      confirm({
                        title: `Restart ${unitName(s.name)}`,
                        description: `Restarts ${s.name} on prague. Only units on the API's restart list can be restarted.`,
                        action: "Restart",
                        run: (pin) => api.post<Job>(`/services/${encodeURIComponent(s.name)}/restart`, {}, pin),
                      })
                    }
                  >
                    <RefreshCw />
                  </Button>
                )}
              </Row>
            ))}
            {services.loading && <Skeleton className="h-40 w-full" />}
          </Section>

          {/* 05 — jobs */}
          <Section id="jobs" index={5} eyebrow="Jobs" title="Recent operations">
            {(jobs.data ?? []).slice(0, 10).map((j) => (
              <Row key={j.id} onClick={() => setOpenJob(j.id)}>
                <Dot tone={jobTone(j.state)} pulse={j.state === "running"} />
                <span className="text-sm capitalize text-ink">{j.kind}</span>
                <span className="flex-1 truncate text-xs text-muted">
                  {j.params?.unit ?? j.params?.generation ?? ""} {j.actor}
                </span>
                <Badge tone={jobTone(j.state)}>{j.state}</Badge>
                <span className="w-16 text-right text-xs text-muted">{relativeTime(j.created)}</span>
              </Row>
            ))}
            {jobs.data?.length === 0 && <Empty>No operations yet. Deploys, rollbacks and restarts appear here.</Empty>}
          </Section>
        </div>

        <footer className="mt-20 border-t border-line pt-8 text-center">
          <p className="font-display text-lg italic text-muted">ivali · nixos-infrastructure</p>
        </footer>
      </div>

      <nav className="fixed inset-x-0 bottom-0 z-30 flex justify-center pb-[max(1rem,env(safe-area-inset-bottom))]">
        <div className="flex gap-1 rounded-full border border-line bg-surface/90 p-1 shadow-xl backdrop-blur-md">
          {nav.map(([id, label]) => (
            <a key={id} href={`#${id}`} className="rounded-full px-3 py-2 text-[0.7rem] font-medium uppercase tracking-[0.14em] text-muted transition-colors hover:bg-raised hover:text-ink">
              {label}
            </a>
          ))}
        </div>
      </nav>

      <ConfirmDialog
        open={!!pending}
        onOpenChange={(o) => !o && setPending(undefined)}
        title={pending?.title ?? ""}
        description={pending?.description ?? ""}
        action={pending?.action ?? ""}
        danger={pending?.danger}
        onConfirm={(pin) => launch(pending!.run, pin)}
      />
      <JobLog jobId={openJob} onClose={() => setOpenJob(undefined)} />
    </div>
  );
}

function NotOperator() {
  return (
    <div className="grain grid min-h-dvh place-items-center px-6 text-center">
      <div className="animate-rise">
        <p className="eyebrow">401 — Not an operator</p>
        <h1 className="mt-5 font-display text-5xl text-ink">
          This tailnet user is <em className="text-gold">not known</em>
        </h1>
        <p className="mt-5 text-sm text-muted">Sign in to Tailscale on this device as the operator's account.</p>
      </div>
    </div>
  );
}

function verdictColour(tone: Tone): string {
  return { ok: "text-gold", warn: "text-warn", bad: "text-bad", active: "text-gold-soft", unknown: "text-muted" }[tone];
}

function deployTone(status: string | undefined): Tone {
  const s = (status ?? "").toLowerCase();
  if (s.includes("success") || s === "deployed" || s === "succeeded") return "ok";
  if (s.includes("fail") || s.includes("rolled")) return "bad";
  if (s.includes("progress") || s.includes("running")) return "active";
  return "unknown";
}

function countChecks(h: Health | undefined): string {
  const cs = Object.values(h?.components ?? {});
  if (!cs.length) return "—";
  return `${cs.filter((c) => c.healthy).length}/${cs.length}`;
}

// "3 days, 4:12" or "4h12m…" from the API → the largest unit.
function shortUptime(u: string): string {
  const m = u.match(/(\d+)\s*(day|d)\b/);
  if (m) return `${m[1]} d`;
  const h = u.match(/(\d+)\s*h/);
  if (h) return `${h[1]} h`;
  return u.split(",")[0];
}
