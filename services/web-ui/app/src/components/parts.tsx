import type { ReactNode } from "react";
import type { Tone } from "@/lib/status";
import { cn } from "@/lib/utils";

const dotTone: Record<Tone, string> = {
  ok: "bg-ok text-ok/40",
  warn: "bg-warn text-warn/40",
  bad: "bg-bad text-bad/40",
  active: "bg-gold text-gold/40",
  unknown: "bg-muted text-muted/30",
};

export function Dot({ tone, pulse }: { tone: Tone; pulse?: boolean }) {
  return <span className={cn("inline-block size-2 shrink-0 rounded-full", dotTone[tone], pulse && "animate-pulse-dot")} />;
}

// A numbered section, as on the portfolio: "02 — Deploy" and a serif title
// whose last word is the italic gold accent.
export function Section({
  id,
  index,
  eyebrow,
  title,
  children,
  aside,
}: {
  id: string;
  index: number;
  eyebrow: string;
  title: string;
  children: ReactNode;
  aside?: ReactNode;
}) {
  const words = title.split(" ");
  const accent = words.pop();
  return (
    <section id={id} className="scroll-mt-6 animate-rise border-t border-line pt-10">
      <div className="flex items-end justify-between gap-4">
        <div>
          <p className="eyebrow">
            {String(index).padStart(2, "0")} — {eyebrow}
          </p>
          <h2 className="mt-3 font-display text-4xl leading-none text-ink">
            {words.join(" ")} <em className="text-gold">{accent}</em>
          </h2>
        </div>
        {aside}
      </div>
      <div className="mt-7">{children}</div>
    </section>
  );
}

export function Stat({ label, value, hint }: { label: string; value: ReactNode; hint?: ReactNode }) {
  return (
    <div className="border-l border-line pl-4">
      <p className="eyebrow">{label}</p>
      <div className="mt-2 font-display text-3xl leading-none text-ink">{value}</div>
      {hint && <p className="mt-1.5 text-xs text-muted">{hint}</p>}
    </div>
  );
}

export function Row({ children, onClick }: { children: ReactNode; onClick?: () => void }) {
  const Comp = onClick ? "button" : "div";
  return (
    <Comp
      onClick={onClick}
      className={cn(
        "flex w-full items-center gap-3 border-b border-line py-3.5 text-left last:border-b-0",
        onClick && "transition-colors duration-500 ease-out-soft hover:text-gold-soft",
      )}
    >
      {children}
    </Comp>
  );
}

export function Empty({ children }: { children: ReactNode }) {
  return <p className="py-6 text-center text-sm text-muted">{children}</p>;
}
