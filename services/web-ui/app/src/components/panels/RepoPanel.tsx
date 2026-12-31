import { ArrowDownToLine, FlaskConical, GitBranch, RefreshCw } from "lucide-react";
import { useState } from "react";
import { Empty, Row, Section, Stat } from "@/components/parts";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { type Act, canOperate } from "@/lib/act";
import { api } from "@/lib/api";
import { relativeTime, shortSha } from "@/lib/status";
import type { Job, RepoStatus } from "@/lib/types";
import { usePoll } from "@/lib/usePoll";

// The repository on the laptop: branch, ahead/behind, changes and recent
// commits; fetch, a fast-forward pull and the flake's checks as jobs.
export function RepoPanel({ index, act, busy }: { index: number; act: Act; busy: boolean }) {
  const repo = usePoll(() => api.get<RepoStatus>("/repo"), 20_000);
  const checks = usePoll(() => api.get<string[]>("/repo/checks"), 600_000);
  const [check, setCheck] = useState("");
  const r = repo.data;
  const can = canOperate(act.role);
  const tracked = (r?.changes ?? []).filter((c) => c.status !== "??").length;

  return (
    <Section
      id="repo"
      index={index}
      eyebrow="Repository"
      title="The source of truth"
      aside={r && <Badge tone={tracked ? "warn" : "ok"}>{tracked ? `${r.changed} changed` : "clean"}</Badge>}
    >
      <Card>
        <div className="flex items-center gap-2 text-sm text-muted">
          <GitBranch className="size-4 text-gold" />
          <span className="font-mono text-ink">{r?.branch ?? "…"}</span>
          {r?.upstream && <span className="truncate">→ {r.upstream}</span>}
        </div>
        <div className="mt-6 grid grid-cols-3 gap-4">
          <Stat label="Ahead" value={r?.ahead ?? "—"} hint="to push" />
          <Stat label="Behind" value={r?.behind ?? "—"} hint="to pull" />
          <Stat label="HEAD" value={<span className="font-mono text-xl">{shortSha(r?.head)}</span>} hint={`fetched ${relativeTime(r?.fetched_at)}`} />
        </div>
        <div className="mt-6 flex flex-wrap gap-3">
          <Button
            variant="outline"
            disabled={!can || busy}
            onClick={() =>
              act.quickJob({
                title: "Fetch",
                description: "git fetch --all --prune on the laptop, with your SSH agent.",
                action: "Fetch",
                start: (pin) => api.post<Job>("/repo/fetch", {}, pin),
              })
            }
          >
            <RefreshCw /> Fetch
          </Button>
          <Button
            disabled={act.role !== "admin" || busy || tracked > 0}
            onClick={() =>
              act.job({
                title: "Pull",
                description: `Fast-forwards ${r?.branch ?? "the branch"} to ${r?.upstream ?? "its upstream"}. Refused if it has diverged.`,
                action: "Pull",
                start: (pin) => api.post<Job>("/repo/pull", {}, pin),
              })
            }
          >
            <ArrowDownToLine /> Pull
          </Button>
        </div>
        {tracked > 0 && <p className="mt-4 text-xs text-warn">Pull is off while tracked files have changes; commit or stash them at the laptop.</p>}
      </Card>

      <div className="mt-8">
        <p className="eyebrow">Checks</p>
        <div className="mt-3 flex flex-wrap items-center gap-3">
          <select
            aria-label="Check"
            value={check}
            onChange={(e) => setCheck(e.target.value)}
            className="min-w-0 flex-1 rounded-full border border-line bg-surface px-4 py-2.5 text-sm text-ink outline-none focus:border-gold"
          >
            <option value="">All checks (nix flake check)</option>
            {(checks.data ?? []).map((c) => (
              <option key={c} value={c}>
                {c}
              </option>
            ))}
          </select>
          <Button
            variant="outline"
            disabled={!can || busy}
            onClick={() =>
              act.quickJob({
                title: check ? `Check ${check}` : "Run every check",
                description: check ? `nix build -L of checks.x86_64-linux.${check}.` : "nix flake check -L --keep-going: this can take a long time.",
                action: "Run",
                start: (pin) => api.post<Job>("/repo/checks", check ? { name: check } : {}, pin),
              })
            }
          >
            <FlaskConical /> Run
          </Button>
        </div>
        <p className="mt-2 text-xs text-muted">{checks.data ? `${checks.data.length} checks` : "Listing checks…"}</p>
      </div>

      {r && r.changes.length > 0 && (
        <div className="mt-8">
          <p className="eyebrow">Changes</p>
          <div className="mt-3">
            {r.changes.slice(0, 10).map((c) => (
              <Row key={c.path}>
                <span className={`w-8 font-mono text-xs ${c.status === "??" ? "text-muted" : "text-warn"}`}>{c.status.replace(/\./g, " ")}</span>
                <span className="min-w-0 flex-1 truncate font-mono text-xs text-ink">{c.path}</span>
              </Row>
            ))}
            {r.changed > 10 && <p className="pt-3 text-xs text-muted">and {r.changed - 10} more</p>}
          </div>
        </div>
      )}

      <div className="mt-8">
        <p className="eyebrow">Recent commits</p>
        <div className="mt-3">
          {(r?.commits ?? []).map((c) => (
            <Row key={c.sha}>
              <span className="font-mono text-xs text-gold-soft">{shortSha(c.sha)}</span>
              <span className="min-w-0 flex-1 truncate text-sm text-ink">{c.subject}</span>
              <span className="w-16 text-right text-xs text-muted">{relativeTime(c.date)}</span>
            </Row>
          ))}
          {repo.error && !r && <Empty>The repository is unavailable.</Empty>}
        </div>
      </div>
    </Section>
  );
}
