import { Play, TerminalSquare, Zap } from "lucide-react";
import { useState } from "react";
import { Empty, Row, Section } from "@/components/parts";
import { SchedulesCard } from "@/components/panels/SchedulesCard";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { type Act, canOperate } from "@/lib/act";
import { api } from "@/lib/api";
import { jobTone, relativeTime } from "@/lib/status";
import type { Job, Routine } from "@/lib/types";
import { usePoll } from "@/lib/usePoll";

// Routines declared in Nix (one tap) and a shell on the laptop (admin, the
// PIN every time). Both are jobs: their output streams into the job's log.
export function AutomatePanel({ index, act, jobs }: { index: number; act: Act; jobs?: Job[] }) {
  const routines = usePoll(() => api.get<Routine[]>("/routines"), 300_000);
  const [command, setCommand] = useState("");
  const isAdmin = act.role === "admin";
  const recent = Array.from(new Set((jobs ?? []).filter((j) => j.kind === "shell" && j.params?.command).map((j) => j.params!.command))).slice(0, 5);

  function run(e: React.FormEvent) {
    e.preventDefault();
    const cmd = command.trim();
    if (!cmd) return;
    act.job({
      title: "Run on the laptop",
      description: `bash -lc as ivali in the desktop session, from the home directory, for up to 10 minutes: ${cmd}`,
      action: "Run",
      danger: true,
      start: (pin) => api.post<Job>("/shell", { command: cmd }, pin),
    });
  }

  return (
    <Section id="automate" index={index} eyebrow="Automate" title="Run anything, anywhere">
      <p className="eyebrow">Routines</p>
      <div className="mt-3 grid gap-2 sm:grid-cols-2">
        {(routines.data ?? []).map((r) => (
          <button
            key={r.name}
            disabled={!canOperate(act.role)}
            onClick={() =>
              act.quickJob({
                title: `Run ${r.name}`,
                description: r.description || `The ${r.name} routine.`,
                action: "Run",
                start: (pin) => api.post<Job>(`/routines/${encodeURIComponent(r.name)}/run`, {}, pin),
              })
            }
            className="flex items-center gap-3 rounded-2xl border border-line px-4 py-3 text-left transition-colors duration-500 ease-out-soft hover:border-gold disabled:opacity-40"
          >
            <Zap className="size-4 shrink-0 text-gold" />
            <span className="min-w-0">
              <span className="block font-display text-xl capitalize text-ink">{r.name}</span>
              <span className="block truncate text-xs text-muted">{r.description}</span>
            </span>
          </button>
        ))}
      </div>
      {routines.data?.length === 0 && <Empty>No routines yet: declare them in ivali.services.webUI.routines.</Empty>}
      <SchedulesCard act={act} routines={routines.data ?? []} />

      <form onSubmit={run} className="mt-10">
        <p className="eyebrow">Shell</p>
        <label className="mt-3 flex items-center gap-3 rounded-2xl border border-line bg-bg/60 px-4 py-3 font-mono text-sm focus-within:border-gold">
          <span className="text-gold">❯</span>
          <input
            aria-label="Command"
            autoCapitalize="off"
            autoCorrect="off"
            spellCheck={false}
            placeholder={isAdmin ? "uptime && df -h /" : "needs the admin role"}
            disabled={!isAdmin}
            value={command}
            onChange={(e) => setCommand(e.target.value)}
            className="w-full bg-transparent text-ink outline-none placeholder:text-muted"
          />
        </label>
        <div className="mt-3 flex flex-wrap items-center gap-2">
          <Button type="submit" size="sm" disabled={!isAdmin || !command.trim()}>
            <TerminalSquare /> Run
          </Button>
          {recent.map((c) => (
            <button
              key={c}
              type="button"
              onClick={() => setCommand(c)}
              className="max-w-[14rem] truncate rounded-full border border-line px-3 py-1 font-mono text-[0.7rem] text-muted hover:text-ink"
            >
              {c}
            </button>
          ))}
        </div>
        <p className="mt-3 text-xs text-muted">
          Runs as you, outside the API's sandbox. Every command is confirmed with the PIN and kept in the job and audit log.
        </p>
      </form>

      <div className="mt-8">
        {(jobs ?? [])
          .filter((j) => j.kind === "shell" || j.kind === "routine")
          .slice(0, 4)
          .map((j) => (
            <Row key={j.id}>
              <Play className="size-3.5 text-muted" />
              <span className="min-w-0 flex-1 truncate font-mono text-xs text-ink">{j.params?.command ?? j.params?.routine}</span>
              <Badge tone={jobTone(j.state)}>{j.state}</Badge>
              <span className="w-16 text-right text-xs text-muted">{relativeTime(j.created)}</span>
            </Row>
          ))}
      </div>
    </Section>
  );
}
