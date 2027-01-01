import { ShieldAlert } from "lucide-react";
import { useEffect, useState } from "react";
import { Button } from "@/components/ui/button";
import { type Act, canOperate } from "@/lib/act";
import { api } from "@/lib/api";
import type { PendingKeep } from "@/lib/types";
import { usePoll } from "@/lib/usePoll";

// Keep-or-revert: a deploy that changed access settings rolls back unless
// it is kept in time. Keeping it from here proves the operator can still
// reach prague.
export function KeepBanner({ act }: { act: Act }) {
  const pending = usePoll(() => api.get<PendingKeep | null>("/deployments/pending-keep"), 5_000);
  const [, tick] = useState(0);
  useEffect(() => {
    const id = setInterval(() => tick((n) => n + 1), 1000);
    return () => clearInterval(id);
  }, []);
  const p = pending.data;
  if (!p) return null;
  const left = Math.max(0, Math.round((Date.parse(p.deadline) - Date.now()) / 1000));
  if (left === 0) return null;

  return (
    <div role="alert" className="mb-10 rounded-2xl border border-warn/50 bg-warn/10 p-5">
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
            await api.post<PendingKeep>("/deployments/keep", {}, pin);
            act.say("Kept: it will not roll back.", "ok");
            void pending.refresh();
          })
        }
      >
        Keep it
      </Button>
    </div>
  );
}
