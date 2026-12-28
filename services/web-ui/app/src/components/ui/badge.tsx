import { cva, type VariantProps } from "class-variance-authority";
import * as React from "react";
import { cn } from "@/lib/utils";

// shadcn/ui Badge, toned by state.
const badgeVariants = cva(
  "inline-flex items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-[0.7rem] font-medium tracking-wide",
  {
    variants: {
      tone: {
        ok: "border-ok/30 text-ok",
        warn: "border-warn/30 text-warn",
        bad: "border-bad/40 text-bad",
        active: "border-gold/40 text-gold-soft",
        unknown: "border-line text-muted",
      },
    },
    defaultVariants: { tone: "unknown" },
  },
);

export function Badge({
  className,
  tone,
  ...props
}: React.HTMLAttributes<HTMLSpanElement> & VariantProps<typeof badgeVariants>) {
  return <span className={cn(badgeVariants({ tone }), className)} {...props} />;
}
