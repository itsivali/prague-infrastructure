import { useEffect, useRef, useState } from "react";
import { Badge } from "@/components/ui/badge";
import { Dialog, DialogContent, DialogDescription, DialogTitle } from "@/components/ui/dialog";
import { api } from "@/lib/api";
import { jobTone, relativeTime } from "@/lib/status";
import type { CommandResult, Job, JobEvent } from "@/lib/types";

// A job's state and its live log, from GET /jobs/{id} and the job's
// Server-Sent Events (job.log lines, job.updated state changes).
export function JobLog({ jobId, onClose }: { jobId?: string; onClose: () => void }) {
  const [job, setJob] = useState<Job>();
  const [lines, setLines] = useState<JobEvent[]>([]);
  const end = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!jobId) return;
    setJob(undefined);
    setLines([]);
    const reload = () => api.get<Job>(`/jobs/${encodeURIComponent(jobId)}`).then(setJob, () => {});
    void reload();
    const es = new EventSource(`/api/v1/events?job=${encodeURIComponent(jobId)}`);
    es.addEventListener("job.log", (e) => {
      try {
        const ev = JSON.parse((e as MessageEvent).data) as JobEvent;
        setLines((ls) => [...ls.slice(-499), ev]);
      } catch {
        /* a malformed line is skipped */
      }
    });
    es.addEventListener("job.updated", () => void reload());
    return () => es.close();
  }, [jobId]);

  useEffect(() => {
    end.current?.scrollIntoView({ block: "end" });
  }, [lines.length]);

  // A session command's result: its exit status, and its output when the
  // live lines were missed (the job finished before the log opened).
  const result = job?.result && typeof job.result === "object" && "exit_code" in job.result ? (job.result as CommandResult) : undefined;
  const finished = job && job.state !== "running" && job.state !== "queued";
  const command = job?.params?.command ?? job?.params?.routine ?? job?.params?.check ?? job?.params?.unit;

  return (
    <Dialog open={!!jobId} onOpenChange={(o) => !o && onClose()}>
      <DialogContent className="sm:max-w-2xl">
        <p className="eyebrow">Job {jobId?.slice(0, 8)}</p>
        <DialogTitle className="mt-3 capitalize">{job?.kind ?? "…"}</DialogTitle>
        <DialogDescription className="flex flex-wrap items-center gap-2">
          {job && <Badge tone={jobTone(job.state)}>{job.state}</Badge>}
          {job && (
            <span>
              by {job.actor} · {relativeTime(job.created)}
            </span>
          )}
          {result && finished && <span>· exit {result.exit_code}</span>}
        </DialogDescription>
        {command && <p className="mt-4 truncate font-mono text-xs text-gold-soft">❯ {command}</p>}
        {job?.error && <p className="mt-4 text-sm text-bad">{job.error}</p>}
        <div className="mt-6 max-h-[50dvh] overflow-y-auto rounded-xl border border-line bg-bg/60 p-4 font-mono text-[0.72rem] leading-relaxed text-muted">
          {lines.length === 0 && result?.output ? (
            <pre className="whitespace-pre-wrap break-words">{result.output}</pre>
          ) : lines.length === 0 ? (
            <p>{finished ? "No log for this job." : "Waiting for output…"}</p>
          ) : (
            lines.map((l) => (
              <p key={l.id} className={l.severity === "error" || l.severity === "critical" ? "text-bad" : undefined}>
                {l.message}
              </p>
            ))
          )}
          <div ref={end} />
        </div>
      </DialogContent>
    </Dialog>
  );
}
