import { ArrowUpRight, Camera, Download, Lock, LockOpen, Pause, Power, Radio, RefreshCw, RotateCcw, RotateCw, Rocket } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { ConfirmDialog } from "@/components/ConfirmDialog";
import { JobLog } from "@/components/JobLog";
import { KeepBanner } from "@/components/KeepBanner";
import { AutomatePanel } from "@/components/panels/AutomatePanel";
import { DesktopPanel } from "@/components/panels/DesktopPanel";
import { FocusPanel } from "@/components/panels/FocusPanel";
import { RepoPanel } from "@/components/panels/RepoPanel";
import { SystemPanel } from "@/components/panels/SystemPanel";
import { Dot, Empty, Row, Section, Stat } from "@/components/parts";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogTitle } from "@/components/ui/dialog";
import { Skeleton } from "@/components/ui/skeleton";
import type { Act, JobRequest } from "@/lib/act";
import { api, ApiError } from "@/lib/api";
import { jobTone, relativeTime, shortSha, summarize, unitName, type Tone } from "@/lib/status";
import type { Deployment, Drift, Generation, Health, Identity, Job, Service } from "@/lib/types";
import { usePoll } from "@/lib/usePoll";

interface Pending {
  title: string;
  description: string;
  action: string;
  danger?: boolean;
  run: (pin: string) => Promise<void>;
}

const nav = [
  ["overview", "Overview"],
  ["focus", "Focus"],
  ["desktop", "Desktop"],
  ["automate", "Automate"],
  ["system", "System"],
  ["repo", "Repo"],
  ["deploy", "Deploy"],
  ["health", "Health"],
  ["services", "Services"],
  ["laptop", "Power"],
  ["jobs", "Jobs"],
] as const;

// Session commands run on the API's task lane (issue #170): they neither
// wait for nor block deploys, rollbacks, restarts and power actions.
const taskKinds = new Set<Job["kind"]>(["shell", "routine", "fetch", "pull", "check"]);

// A PIN confirmed in the last five minutes is reused for quick controls
// (volume, media, windows, apps…). It lives only in this page's memory.
const PIN_MEMORY_MS = 5 * 60_000;
// The live view: a preview frame every LIVE_FRAME_MS after the last one
// arrived, for at most LIVE_MS.
const LIVE_FRAME_MS = 2_000;
const LIVE_MS = 2 * 60_000;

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
  const [shot, setShot] = useState<{ src: string; at: Date }>();
  const [liveUntil, setLiveUntil] = useState(0);
  const shotOpen = !!shot;
  const remembered = useRef<{ pin: string; until: number }>(undefined);
  const [unlockedUntil, setUnlockedUntil] = useState(0);
  const [notice, setNotice] = useState<{ text: string; tone: Tone; at: number }>();
  const [, tick] = useState(0);

  useEffect(() => {
    if (!unlockedUntil) return;
    const id = setInterval(() => {
      tick((n) => n + 1);
      if (Date.now() >= unlockedUntil) {
        remembered.current = undefined;
        setUnlockedUntil(0);
      }
    }, 1000);
    return () => clearInterval(id);
  }, [unlockedUntil]);
  // The live view's loop: frames with the remembered PIN while the dialog
  // is open, paused while the app is in the background.
  useEffect(() => {
    if (!liveUntil || !shotOpen) return;
    let stopped = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const frame = async () => {
      if (stopped) return;
      const r = remembered.current;
      if (Date.now() >= liveUntil || !r || r.until <= Date.now()) {
        setLiveUntil(0);
        return;
      }
      if (document.visibilityState !== "hidden") {
        try {
          const img = await api.postBlob("/laptop/screenshot", r.pin, { preview: true });
          const src = await dataURL(img);
          if (!stopped) setShot({ src, at: new Date() });
        } catch (err) {
          if (!stopped) {
            setLiveUntil(0);
            setNotice({ text: err instanceof ApiError ? err.message : "The live view stopped.", tone: "bad", at: Date.now() });
          }
          return;
        }
      }
      if (!stopped) timer = setTimeout(frame, LIVE_FRAME_MS);
    };
    void frame();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, [liveUntil, shotOpen]);
  useEffect(() => {
    if (!notice) return;
    const id = setTimeout(() => setNotice(undefined), 4000);
    return () => clearTimeout(id);
  }, [notice]);

  if (me.error?.status === 401) return <NotOperator />;

  const role = me.data?.role;
  const isAdmin = role === "admin";
  const canRestart = role === "admin" || role === "operator";
  const verdict = summarize(health.data, drift.data, services.data);
  const reachable = !(me.error?.code === "network" || health.error?.code === "network");
  const active = (jobs.data ?? []).filter((j) => j.state === "running" || j.state === "queued");
  const running = active.find((j) => !taskKinds.has(j.kind));
  const runningTask = active.find((j) => taskKinds.has(j.kind));

  function remember(pin: string) {
    const until = Date.now() + PIN_MEMORY_MS;
    remembered.current = { pin, until };
    setUnlockedUntil(until);
  }
  function forget() {
    remembered.current = undefined;
    setUnlockedUntil(0);
  }
  function say(text: string, tone: Tone = "active") {
    setNotice({ text, tone, at: Date.now() });
  }
  // Every confirmed PIN also unlocks the quick controls for five minutes.
  function confirm(p: Pending) {
    setPending({
      ...p,
      run: async (pin) => {
        await p.run(pin);
        remember(pin);
      },
    });
  }
  // quick runs with the remembered PIN, asking for it when there is none
  // or the API refused it.
  function quick(title: string, run: (pin: string) => Promise<void>) {
    const r = remembered.current;
    if (r && r.until > Date.now()) {
      run(r.pin).catch((err) => {
        if (err instanceof ApiError && err.status === 401 && err.code !== "pin_locked") {
          forget();
          quick(title, run);
          return;
        }
        say(err instanceof ApiError ? err.message : "Something went wrong.", "bad");
      });
      return;
    }
    confirm({ title, description: "Confirm with your PIN. Quick controls then stay unlocked on this phone for five minutes.", action: "Unlock", run });
  }
  // job confirms a mutation that starts a job, then opens the job's log.
  function job(p: JobRequest) {
    const { start, ...rest } = p;
    confirm({
      ...rest,
      run: async (pin) => {
        const j = await start(pin);
        void jobs.refresh();
        setOpenJob(j.id);
      },
    });
  }
  // quickJob is a job started with the remembered PIN.
  function quickJob(p: JobRequest) {
    quick(p.title, async (pin) => {
      const j = await p.start(pin);
      void jobs.refresh();
      setOpenJob(j.id);
    });
  }
  const act: Act = { role, quick, job, quickJob, say };
  async function capture(pin: string) {
    const img = await api.postBlob("/laptop/screenshot", pin);
    setShot({ src: await dataURL(img), at: new Date() });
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
          <div className="flex items-center gap-3">
            {unlockedUntil > 0 && (
              <button
                onClick={forget}
                aria-label="Lock quick controls"
                className="flex items-center gap-1.5 rounded-full border border-gold/40 px-2.5 py-1 text-[0.68rem] text-gold-soft"
              >
                <LockOpen className="size-3" /> {countdown(unlockedUntil)}
              </button>
            )}
            <p className="eyebrow">{me.data ? `${me.data.name} · ${me.data.role}` : "…"}</p>
          </div>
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
            <Stat
              label="Generation"
              value={drift.data?.generation_active ?? <Skeleton className="h-8 w-12" />}
              hint={drift.data?.generation_drift ? `expected ${drift.data.generation_expected}` : "in sync"}
            />
            <Stat
              label="Commit"
              value={<span className="font-mono text-xl">{shortSha(drift.data?.git_deployed_commit)}</span>}
              hint={drift.data?.git_drift ? `main is ${shortSha(drift.data.git_desired_commit)}` : "matches main"}
            />
            <Stat label="Uptime" value={health.data?.uptime ? shortUptime(health.data.uptime) : "—"} hint="since boot" />
            <Stat label="Checks" value={countChecks(health.data)} hint="components healthy" />
          </div>
        </section>

        <div className="space-y-14">
          <KeepBanner act={act} />
          <FocusPanel index={2} act={act} />
          {/* 02 — deploy */}
          <Section id="deploy" index={3} eyebrow="Deploy" title="Ship and recover">
            <Card>
              <div className="flex items-start justify-between gap-4">
                <div>
                  <p className="eyebrow">Latest deployment</p>
                  <p className="mt-3 font-display text-2xl text-ink">{latest.data ? `Generation ${latest.data.generation}` : "—"}</p>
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
                    job({
                      title: "Deploy main",
                      description: "Fetches main, builds it and switches prague to the new generation. Health is checked afterwards; a failure rolls back.",
                      action: "Deploy",
                      start: (pin) => api.post<Job>("/deployments", {}, pin),
                    })
                  }
                >
                  <Rocket /> Deploy main
                </Button>
                <Button
                  variant="danger"
                  disabled={!isAdmin || !!running}
                  onClick={() =>
                    job({
                      title: "Roll back",
                      description: "Switches prague to the newest generation older than the running one.",
                      action: "Roll back",
                      danger: true,
                      start: (pin) => api.post<Job>("/rollbacks", {}, pin),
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
                            job({
                              title: `Return to ${g.number}`,
                              description: `Switches prague to generation ${g.number}, built ${relativeTime(g.date)}.`,
                              action: "Roll back",
                              danger: true,
                              start: (pin) => api.post<Job>("/rollbacks", { generation: g.number }, pin),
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
            index={4}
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
          <Section id="services" index={5} eyebrow="Services" title="What keeps it running">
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
                      job({
                        title: `Restart ${unitName(s.name)}`,
                        description: `Restarts ${s.name} on prague. Only units on the API's restart list can be restarted.`,
                        action: "Restart",
                        start: (pin) => api.post<Job>(`/services/${encodeURIComponent(s.name)}/restart`, {}, pin),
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

          {/* 05 — the laptop */}
          <Section id="laptop" index={6} eyebrow="Laptop" title="In your pocket">
            <div className="grid grid-cols-2 gap-3">
              <Button
                variant="outline"
                className="h-20 flex-col rounded-2xl"
                disabled={!canRestart}
                onClick={() =>
                  job({
                    title: "Lock the laptop",
                    description: "Locks the desktop session on prague; it unlocks with your password at the laptop.",
                    action: "Lock",
                    start: (pin) => api.post<Job>("/laptop/lock", {}, pin),
                  })
                }
              >
                <Lock /> Lock
              </Button>
              <Button
                variant="outline"
                className="h-20 flex-col rounded-2xl"
                disabled={!canRestart}
                onClick={() =>
                  confirm({
                    title: "Take a screenshot",
                    description: "Captures prague's screen and shows it here. It is never stored; the capture is recorded in the audit log.",
                    action: "Capture",
                    run: capture,
                  })
                }
              >
                <Camera /> Screenshot
              </Button>
              <Button
                variant="danger"
                className="h-20 flex-col rounded-2xl"
                disabled={!isAdmin || !!running}
                onClick={() =>
                  job({
                    title: "Reboot prague",
                    description:
                      "Restarts the laptop. The control plane is unreachable until it is back, usually two to three minutes. Refused while a deploy is running.",
                    action: "Reboot",
                    danger: true,
                    start: (pin) => api.post<Job>("/laptop/reboot", {}, pin),
                  })
                }
              >
                <RotateCw /> Reboot
              </Button>
              <Button
                variant="danger"
                className="h-20 flex-col rounded-2xl"
                disabled={!isAdmin || !!running}
                onClick={() =>
                  job({
                    title: "Power off prague",
                    description: "Shuts the laptop down. Nothing can turn it back on remotely: it stays off until someone presses the power button.",
                    action: "Power off",
                    danger: true,
                    start: (pin) => api.post<Job>("/laptop/poweroff", {}, pin),
                  })
                }
              >
                <Power /> Power off
              </Button>
            </div>
            {role === "viewer" && <p className="mt-5 text-xs text-muted">Laptop actions need the operator role; reboot and power off need admin.</p>}
          </Section>

          <DesktopPanel index={7} act={act} />
          <AutomatePanel index={8} act={act} jobs={jobs.data} />
          <SystemPanel index={9} />
          <RepoPanel index={10} act={act} busy={!!runningTask} />

          {/* 10 — jobs */}
          <Section id="jobs" index={11} eyebrow="Jobs" title="Recent operations">
            {(jobs.data ?? []).slice(0, 10).map((j) => (
              <Row key={j.id} onClick={() => setOpenJob(j.id)}>
                <Dot tone={jobTone(j.state)} pulse={j.state === "running"} />
                <span className="text-sm capitalize text-ink">{j.kind}</span>
                <span className="flex-1 truncate text-xs text-muted">
                  {j.params?.unit ?? j.params?.generation ?? j.params?.routine ?? j.params?.check ?? j.params?.command ?? ""} {j.actor}
                </span>
                <Badge tone={jobTone(j.state)}>{j.state}</Badge>
                <span className="w-16 text-right text-xs text-muted">{relativeTime(j.created)}</span>
              </Row>
            ))}
            {jobs.data?.length === 0 && <Empty>No operations yet. Deploys, rollbacks and restarts appear here.</Empty>}
          </Section>
        </div>

        <footer className="mt-20 border-t border-line pt-8 text-center">
          <p className="font-display text-lg italic text-muted">ivali · prague-infrastructure</p>
        </footer>
      </div>

      {notice && (
        <div role="status" className="fixed inset-x-0 bottom-20 z-40 flex justify-center px-4 pb-[env(safe-area-inset-bottom)]">
          <p
            key={notice.at}
            className={`animate-rise rounded-full border bg-surface/95 px-4 py-2 text-sm shadow-xl backdrop-blur-md ${{ ok: "border-ok/30 text-ok", warn: "border-warn/30 text-warn", bad: "border-bad/40 text-bad", active: "border-gold/40 text-gold-soft", unknown: "border-line text-muted" }[notice.tone]}`}
          >
            {notice.text}
          </p>
        </div>
      )}

      <nav className="fixed inset-x-0 bottom-0 z-30 flex justify-center px-3 pb-[max(1rem,env(safe-area-inset-bottom))]">
        <div className="flex max-w-full gap-1 overflow-x-auto rounded-full border border-line bg-surface/90 p-1 shadow-xl backdrop-blur-md [scrollbar-width:none]">
          {nav.map(([id, label]) => (
            <a
              key={id}
              href={`#${id}`}
              className="shrink-0 rounded-full px-3 py-2 text-[0.7rem] font-medium uppercase tracking-[0.14em] text-muted transition-colors hover:bg-raised hover:text-ink"
            >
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
        onConfirm={(pin) => pending!.run(pin)}
      />
      <Dialog
        open={!!shot}
        onOpenChange={(o) => {
          if (!o) {
            setShot(undefined);
            setLiveUntil(0);
          }
        }}
      >
        <DialogContent className="sm:max-w-3xl">
          <p className="eyebrow">{liveUntil ? "Live" : "Screenshot"}</p>
          <DialogTitle className="mt-3">{liveUntil ? "prague, live" : "prague, just now"}</DialogTitle>
          <DialogDescription>
            {liveUntil
              ? `Refreshing every few seconds until ${new Date(liveUntil).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}. Nothing is stored.`
              : `Taken ${shot?.at.toLocaleTimeString()}. Only on this phone; nothing was stored.`}
          </DialogDescription>
          {shot && <img src={shot.src} alt="The laptop's screen" className="mt-6 w-full rounded-xl border border-line" />}
          {shot && (
            <div className="mt-5 grid grid-cols-2 gap-3">
              {liveUntil ? (
                <Button variant="outline" onClick={() => setLiveUntil(0)}>
                  <Pause /> Stop live
                </Button>
              ) : (
                <Button variant="outline" disabled={!canRestart} onClick={() => quick("Live view", async () => setLiveUntil(Date.now() + LIVE_MS))}>
                  <Radio /> Go live
                </Button>
              )}
              <Button asChild variant="outline">
                <a href={shot.src} download={`prague-${shot.at.toISOString().replace(/[:.]/g, "-")}.jpg`}>
                  <Download /> Save
                </a>
              </Button>
            </div>
          )}
        </DialogContent>
      </Dialog>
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

function countdown(until: number): string {
  const s = Math.max(0, Math.round((until - Date.now()) / 1000));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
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

// dataURL reads an image into a data: URL (the API's CSP allows data:
// images, not blob:).
async function dataURL(blob: Blob): Promise<string> {
  const bytes = new Uint8Array(await blob.arrayBuffer());
  let bin = "";
  for (let i = 0; i < bytes.length; i += 0x8000) {
    bin += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  }
  return `data:${blob.type || "image/jpeg"};base64,${btoa(bin)}`;
}
