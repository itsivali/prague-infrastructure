import { ShieldAlert, ShieldCheck, Undo2 } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { Button } from "@/components/ui/button";
import { type Act, canOperate } from "@/lib/act";
import { api } from "@/lib/api";
import type { KeepStatus } from "@/lib/types";
import { usePoll } from "@/lib/usePoll";

const at = (iso: string) => new Date(iso).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });

// Keep-or-revert: a deploy that changed access settings rolls back unless
// it is kept in time. Keeping it from here proves the operator can still
// reach prague. For an hour afterwards it says how it ended. The phone
// push's "Open app" lands here (#keep).
export function KeepBanner({ act }: { act: Act }) {
  const status = usePoll(() => api.get<KeepStatus>("/deployments/pending-keep"), 5_000);
  const ref = useRef<HTMLDivElement>(null);
  const [, tick] = useState(0);
  useEffect(() => {
    const id = setInterval(() => tick((n) => n + 1), 1000);
    return () => clearInterval(id);
  }, []);

  const p = status.data?.pending;
  const last = status.data?.last;
  const left = p ? Math.max(0, Math.round((Date.parse(p.deadline) - Date.now()) / 1000)) : 0;
  const shown = (p && left > 0) || !!last;
  useEffect(() => {
    if (shown && location.hash === "#keep") ref.current?.scrollIntoView?.({ block: "start" });
  }, [shown]);
  if (!shown) return null;

  if (p && left > 0) {
    return (
      <div id="keep" ref={ref} role="alert" className="mb-10 scroll-mt-6 rounded-2xl border border-warn/50 bg-warn/10 p-5">
        <div className="flex items-start gap-3">
          <ShieldAlert className="mt-0.5 size-5 shrink-0 text-warn" />
          <div className="min-w-0 flex-1">
            <p className="text-sm text-ink">Keep this deploy?</p>
            <p className="mt-1 text-xs text-muted">
              {p.commit.slice(0, 7)} changed access settings ({p.files.join(", ")}). It rolls back by itself in{" "}
              <span className="font-mono text-ink">
                {Math.floor(left / 60)}:{String(left % 60).padStart(2, "0")}
              </span>{" "}
              unless you keep it.
            </p>
          </div>
        </div>
        <Button
          className="mt-4 w-full"
          disabled={!canOperate(act.role)}
          onClick={() =>
            act.quick("Keep this deploy", async (pin) => {
              await api.post("/deployments/keep", {}, pin);
              act.say("Kept: it will not roll back.", "ok");
              void status.refresh();
            })
          }
        >
          Keep it
        </Button>
      </div>
    );
  }

  const kept = last!.outcome === "kept";
  const Icon = kept ? ShieldCheck : Undo2;
  return (
    <div
      id="keep"
      ref={ref}
      role="status"
      className={`mb-10 scroll-mt-6 rounded-2xl border p-5 ${kept ? "border-ok/40 bg-ok/5" : "border-warn/50 bg-warn/10"}`}
    >
      <div className="flex items-start gap-3">
        <Icon className={`mt-0.5 size-5 shrink-0 ${kept ? "text-ok" : "text-warn"}`} />
        <div className="min-w-0 flex-1">
          <p className="text-sm text-ink">{kept ? `Kept ${last!.commit.slice(0, 7)} at ${at(last!.at)}` : `Not kept: rolled back at ${at(last!.at)}`}</p>
          <p className="mt-1 text-xs text-muted">
            {kept
              ? `Kept from ${last!.by ?? "somewhere"}. The access change stays.`
              : `${last!.commit.slice(0, 7)} changed access settings and nobody kept it in time, so prague went back to the previous system. It is not retried by itself: deploy again from Deploy below.`}
          </p>
        </div>
      </div>
    </div>
  );
}
