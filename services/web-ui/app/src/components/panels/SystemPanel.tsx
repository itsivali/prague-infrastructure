import { Card } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { Meter } from "@/components/Meter";
import { Empty, Row, Section, Stat } from "@/components/parts";
import { api } from "@/lib/api";
import { bytes, duration, percent } from "@/lib/status";
import type { SystemInfo } from "@/lib/types";
import { usePoll } from "@/lib/usePoll";

// The machine, as fastfetch prints it, with live meters: GET /system.
export function SystemPanel({ index }: { index: number }) {
  const sys = usePoll(() => api.get<SystemInfo>("/system"), 5_000);
  const l = sys.data?.live;
  const a = sys.data?.about;
  const disk = l?.disks?.[0];

  const facts: [string, string | undefined][] = [
    ["OS", a?.os],
    ["Kernel", a?.kernel],
    ["Uptime", l ? duration(l.uptime_seconds) : undefined],
    ["Packages", a?.packages],
    ["Shell", a?.shell],
    ["WM", a?.wm],
    ["CPU", a?.cpu ? `${a.cpu}${l ? ` (${l.cores})` : ""}` : undefined],
    ["GPU", a?.gpu?.join(", ")],
    ["Memory", l ? `${bytes(l.mem_used)} / ${bytes(l.mem_total)} (${percent(l.mem_used, l.mem_total)}%)` : undefined],
    ["Swap", l && l.swap_total ? `${bytes(l.swap_used)} / ${bytes(l.swap_total)}` : undefined],
    ["Disk (/)", disk ? `${bytes(disk.used)} / ${bytes(disk.total)}` : undefined],
    ["Battery", l?.battery ? `${l.battery.percent}% · ${l.battery.status}` : undefined],
    ["Theme", [a?.icons, a?.font].filter(Boolean).join(" · ") || undefined],
    ["Locale", a?.locale],
  ];

  return (
    <Section id="system" index={index} eyebrow="System" title="The machine itself">
      <Card>
        <div className="grid gap-8 sm:grid-cols-[minmax(0,10rem)_1fr]">
          <div>
            <p className="font-display text-5xl italic leading-none text-gold">{a?.host ?? "prague"}</p>
            <p className="mt-2 font-mono text-xs text-muted">{a ? `${a.user}@${a.host}` : "…"}</p>
            <div className="mt-5 flex gap-1.5" aria-hidden>
              {["bg-bad", "bg-warn", "bg-ok", "bg-gold", "bg-gold-soft", "bg-ink"].map((c) => (
                <span key={c} className={`size-3 rounded-full ${c}`} />
              ))}
            </div>
          </div>
          <dl className="grid grid-cols-[5.5rem_1fr] gap-x-4 gap-y-1.5 text-sm">
            {facts.map(([k, v]) => (
              <div key={k} className="contents">
                <dt className="text-gold-soft">{k}</dt>
                <dd className="min-w-0 truncate text-ink">{v ?? (sys.loading ? <Skeleton className="h-4 w-32" /> : "—")}</dd>
              </div>
            ))}
          </dl>
        </div>
      </Card>

      {l && (
        <>
          <div className="mt-8 grid gap-6 sm:grid-cols-2">
            <Meter label="CPU" pct={l.cpu_percent} detail={`load ${l.load.map((x) => x.toFixed(2)).join(" ")}`} />
            <Meter label="Memory" pct={percent(l.mem_used, l.mem_total)} detail={`${bytes(l.mem_available)} free`} />
            <Meter label="Swap" pct={percent(l.swap_used, l.swap_total)} detail={bytes(l.swap_used)} />
            {disk && <Meter label="Disk" pct={percent(disk.used, disk.total)} detail={`${bytes(disk.total - disk.used)} free`} />}
          </div>
          <div className="mt-8 grid grid-cols-3 gap-4">
            <Stat label="Temp" value={l.temp_celsius ? `${Math.round(l.temp_celsius)}°` : "—"} hint="hottest CPU sensor" />
            <Stat
              label="Battery"
              value={l.battery ? `${l.battery.percent}%` : "—"}
              hint={l.battery ? `${l.battery.status}${l.battery.watts ? ` · ${l.battery.watts.toFixed(1)} W` : ""}` : "none"}
            />
            <Stat label="Cache" value={bytes(l.mem_cached).split(" ")[0]} hint={`${bytes(l.mem_cached).split(" ")[1] ?? ""} page cache`} />
          </div>
          <div className="mt-8">
            <p className="eyebrow">Busiest by memory</p>
            <div className="mt-3">
              {(l.processes ?? []).map((p) => (
                <Row key={p.pid}>
                  <span className="w-14 font-mono text-xs text-muted">{p.pid}</span>
                  <span className="flex-1 truncate text-sm text-ink">{p.name.replace(/^\./, "").replace(/-wrap.*$/, "")}</span>
                  <span className="text-xs text-muted">{bytes(p.rss)}</span>
                  <span className="w-12 text-right text-xs text-gold-soft">{p.mem_percent.toFixed(1)}%</span>
                </Row>
              ))}
            </div>
          </div>
        </>
      )}
      {sys.error && !sys.data && <Empty>System information is unavailable ({sys.error.message}).</Empty>}
    </Section>
  );
}
