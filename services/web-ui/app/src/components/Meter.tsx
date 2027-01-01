import { meterTone, type Tone } from "@/lib/status";
import { cn } from "@/lib/utils";

const fill: Record<Tone, string> = {
  ok: "bg-gold",
  warn: "bg-warn",
  bad: "bg-bad",
  active: "bg-gold-soft",
  unknown: "bg-muted",
};

// A hairline usage meter: label and figures above, a thin bar below.
export function Meter({ label, pct, detail }: { label: string; pct: number; detail?: string }) {
  const p = Math.max(0, Math.min(100, pct));
  return (
    <div>
      <div className="flex items-baseline justify-between gap-3">
        <span className="eyebrow">{label}</span>
        <span className="text-xs text-muted">
          <span className="font-display text-xl text-ink">{Math.round(p)}%</span>
          {detail && <span className="ml-2">{detail}</span>}
        </span>
      </div>
      <div
        className="mt-2 h-[3px] overflow-hidden rounded-full bg-line"
        role="meter"
        aria-label={label}
        aria-valuenow={Math.round(p)}
        aria-valuemin={0}
        aria-valuemax={100}
      >
        <div className={cn("h-full rounded-full transition-[width] duration-700 ease-out-soft", fill[meterTone(p)])} style={{ width: `${p}%` }} />
      </div>
    </div>
  );
}
