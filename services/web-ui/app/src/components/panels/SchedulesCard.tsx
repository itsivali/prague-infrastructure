import { AlarmClock, Plus, Trash2 } from "lucide-react";
import { useState } from "react";
import { Empty, Row } from "@/components/parts";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { type Act, canOperate } from "@/lib/act";
import { api } from "@/lib/api";
import { nextRun, relativeTime, scheduleDays } from "@/lib/status";
import type { FocusStatus, Routine, Schedule } from "@/lib/types";
import { usePoll } from "@/lib/usePoll";

const DAYS = ["S", "M", "T", "W", "T", "F", "S"];

// Focus modes and routines on a timer: the laptop runs them itself. A
// Focus schedule has an end, like iPhone's (Sleep 23:00–07:00); a routine
// runs once and a push says how it went.
export function SchedulesCard({ act, routines }: { act: Act; routines: Routine[] }) {
  const schedules = usePoll(() => api.get<Schedule[]>("/schedules"), 60_000);
  const focus = usePoll(() => api.get<FocusStatus>("/focus"), 300_000);
  const modes = focus.data?.modes ?? [];
  const [target, setTarget] = useState("");
  const [time, setTime] = useState("23:00");
  const [end, setEnd] = useState("07:00");
  const [days, setDays] = useState<number[]>([]);
  const can = canOperate(act.role);
  const options = [...modes.map((m) => `focus:${m.name}`), ...routines.map((r) => `routine:${r.name}`)];
  const chosenKey = target || options[0] || "";
  const [kind, name] = chosenKey.split(":") as ["focus" | "routine", string];
  const chosen = name ?? "";
  const labelOf = (s: Schedule) => (s.focus ? `${modes.find((m) => m.name === s.focus)?.label ?? s.focus} Focus` : (s.routine ?? ""));

  function toggleDay(d: number) {
    setDays((cur) => (cur.includes(d) ? cur.filter((x) => x !== d) : [...cur, d].sort()));
  }
  function add(e: React.FormEvent) {
    e.preventDefault();
    if (!chosen) return;
    const body = kind === "focus" ? { focus: chosen, time, end, days } : { routine: chosen, time, days };
    act.quick(`Schedule ${chosen}`, async (pin) => {
      await api.post<Schedule>("/schedules", body, pin);
      act.say(`${chosen} scheduled for ${kind === "focus" ? `${time}–${end}` : time}, ${scheduleDays(days).toLowerCase()}.`, "ok");
      void schedules.refresh();
    });
  }
  function setEnabled(s: Schedule, enabled: boolean) {
    act.quick(`${enabled ? "Resume" : "Pause"} ${labelOf(s)}`, async (pin) => {
      await api.patch<Schedule>(`/schedules/${s.id}`, { enabled }, pin);
      void schedules.refresh();
    });
  }
  function remove(s: Schedule) {
    act.quick(`Delete the ${labelOf(s)} schedule`, async (pin) => {
      await api.del(`/schedules/${s.id}`, pin);
      act.say(`The ${labelOf(s)} schedule is deleted.`);
      void schedules.refresh();
    });
  }

  return (
    <div className="mt-10">
      <p className="eyebrow">Schedules</p>
      <div className="mt-3">
        {(schedules.data ?? []).map((s) => (
          <Row key={s.id}>
            <AlarmClock className={`size-4 shrink-0 ${s.enabled ? "text-gold" : "text-muted"}`} />
            <span className="font-mono text-sm text-ink">{s.end ? `${s.time}–${s.end}` : s.time}</span>
            <span className="min-w-0 flex-1">
              <span className="block truncate text-sm capitalize text-ink">{labelOf(s)}</span>
              <span className="block truncate text-xs text-muted">
                {scheduleDays(s.days)}
                {s.enabled ? ` · next ${nextRun(s.next)}` : " · paused"}
                {s.last_run ? ` · ran ${relativeTime(s.last_run)}` : ""}
              </span>
              {s.last_error && <span className="block truncate text-xs text-bad">{s.last_error}</span>}
            </span>
            <button
              type="button"
              disabled={!can}
              onClick={() => setEnabled(s, !s.enabled)}
              aria-label={`${s.enabled ? "Pause" : "Resume"} ${labelOf(s)} at ${s.time}`}
            >
              <Badge tone={s.enabled ? "ok" : "unknown"}>{s.enabled ? "on" : "off"}</Badge>
            </button>
            <button
              type="button"
              disabled={!can}
              onClick={() => remove(s)}
              aria-label={`Delete ${labelOf(s)} at ${s.time}`}
              className="text-muted hover:text-bad disabled:opacity-40"
            >
              <Trash2 className="size-4" />
            </button>
          </Row>
        ))}
        {schedules.data?.length === 0 && <Empty>Nothing scheduled yet.</Empty>}
      </div>

      {options.length > 0 && (
        <form onSubmit={add} className="mt-4 flex flex-wrap items-center gap-2">
          <select
            aria-label="What to schedule"
            value={chosenKey}
            onChange={(e) => setTarget(e.target.value)}
            className="min-w-0 flex-1 rounded-full border border-line bg-surface px-4 py-2 text-sm capitalize text-ink outline-none focus:border-gold"
          >
            {modes.length > 0 && (
              <optgroup label="Focus">
                {modes.map((m) => (
                  <option key={m.name} value={`focus:${m.name}`}>
                    {m.label}
                  </option>
                ))}
              </optgroup>
            )}
            {routines.length > 0 && (
              <optgroup label="Routines">
                {routines.map((r) => (
                  <option key={r.name} value={`routine:${r.name}`}>
                    {r.name}
                  </option>
                ))}
              </optgroup>
            )}
          </select>
          <input
            aria-label={kind === "focus" ? "From" : "Time"}
            type="time"
            required
            value={time}
            onChange={(e) => setTime(e.target.value)}
            className="rounded-full border border-line bg-surface px-4 py-2 font-mono text-sm text-ink outline-none focus:border-gold"
          />
          {kind === "focus" && (
            <input
              aria-label="To"
              type="time"
              required
              value={end}
              onChange={(e) => setEnd(e.target.value)}
              className="rounded-full border border-line bg-surface px-4 py-2 font-mono text-sm text-ink outline-none focus:border-gold"
            />
          )}
          <div className="flex gap-1" role="group" aria-label="Days (none: every day)">
            {DAYS.map((d, i) => (
              <button
                key={i}
                type="button"
                aria-pressed={days.includes(i)}
                onClick={() => toggleDay(i)}
                className={`size-8 rounded-full border text-xs transition-colors ${days.includes(i) ? "border-gold bg-gold/15 text-gold-soft" : "border-line text-muted"}`}
              >
                {d}
              </button>
            ))}
          </div>
          <Button type="submit" size="sm" disabled={!can || !time || (kind === "focus" && (!end || end === time))}>
            <Plus /> Schedule
          </Button>
        </form>
      )}
      <p className="mt-3 text-xs text-muted">Runs at the laptop's local time, even when this phone is closed. No day picked means every day.</p>
    </div>
  );
}
