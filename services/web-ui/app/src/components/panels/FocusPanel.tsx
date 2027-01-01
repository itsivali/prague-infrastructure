import { Bed, BookOpen, Briefcase, Copy, Gamepad2, type LucideIcon, Moon, Smartphone, User, X } from "lucide-react";
import { useState } from "react";
import { Section } from "@/components/parts";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogTitle } from "@/components/ui/dialog";
import { type Act, canOperate } from "@/lib/act";
import { api } from "@/lib/api";
import { relativeTime } from "@/lib/status";
import type { FocusMode, FocusStatus } from "@/lib/types";
import { usePoll } from "@/lib/usePoll";

// Material Symbols names from Nix, as the app's icons.
const icons: Record<string, LucideIcon> = {
  do_not_disturb_on: Moon,
  work: Briefcase,
  person: User,
  bedtime: Bed,
  menu_book: BookOpen,
  sports_esports: Gamepad2,
};
export const focusIcon = (name: string) => icons[name] ?? Moon;

// focusChoices are iPhone's "Turn on" choices, as API bodies.
export function focusChoices(now: Date = new Date()): { label: string; body: { minutes?: number; until?: string } }[] {
  const at = (days: number, h: number) => {
    const d = new Date(now);
    d.setDate(d.getDate() + days);
    d.setHours(h, 0, 0, 0);
    return d.toISOString();
  };
  const out: { label: string; body: { minutes?: number; until?: string } }[] = [{ label: "For 1 hour", body: { minutes: 60 } }];
  if (now.getHours() < 17) out.push({ label: "Until this evening", body: { until: at(0, 19) } });
  else out.push({ label: "Until tomorrow morning", body: { until: at(1, 7) } });
  out.push({ label: "Until I turn it off", body: {} });
  return out;
}

const sources: Record<string, string> = { app: "from this app", laptop: "on the laptop", shortcut: "from your iPhone", schedule: "on a schedule" };

// Focus, like Control Center: one tile per mode; a tap asks how long, a
// tap on the active one turns it off.
export function FocusPanel({ index, act }: { index: number; act: Act }) {
  const focus = usePoll(() => api.get<FocusStatus>("/focus"), 15_000);
  const [choosing, setChoosing] = useState<FocusMode>();
  const [token, setToken] = useState<string>();
  const f = focus.data;
  const can = canOperate(act.role);
  const active = f?.active ? f.modes.find((m) => m.name === f.active!.mode) : undefined;

  if (focus.error?.status === 503) return null;

  function turnOn(m: FocusMode, body: { minutes?: number; until?: string }) {
    setChoosing(undefined);
    act.quick(`${m.label} Focus`, async (pin) => {
      const st = await api.post<FocusStatus>("/focus", { mode: m.name, ...body }, pin);
      st.warnings?.length ? act.say(`${m.label} is on; not applied: ${st.warnings.join("; ")}`, "warn") : act.say(`${m.label} Focus is on.`, "ok");
      void focus.refresh();
    });
  }
  function turnOff() {
    act.quick("Turn Focus off", async (pin) => {
      await api.del("/focus", pin);
      act.say(`${active?.label ?? "Focus"} is off.`);
      void focus.refresh();
    });
  }
  function newToken() {
    act.quick("Set up iPhone sync", async (pin) => {
      const t = await api.post<{ token: string }>("/focus/shortcut-token", {}, pin);
      setToken(t.token);
      void focus.refresh();
    });
  }

  return (
    <Section
      id="focus"
      index={index}
      eyebrow="Focus"
      title={active ? `${active.label}, on` : "Focus"}
      aside={
        active && (
          <span className="text-xs text-muted">
            {f?.active?.until ? `until ${new Date(f.active.until).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}` : "until off"}
          </span>
        )
      }
    >
      <div className="grid grid-cols-2 gap-3 sm:grid-cols-3">
        {(f?.modes ?? []).map((m) => {
          const Icon = focusIcon(m.icon);
          const on = active?.name === m.name;
          return (
            <button
              key={m.name}
              disabled={!can}
              aria-pressed={on}
              onClick={() => (on ? turnOff() : setChoosing(m))}
              className="flex items-center gap-3 rounded-2xl border px-4 py-3.5 text-left transition-colors duration-500 ease-out-soft disabled:opacity-40"
              style={on ? { borderColor: m.color, background: `${m.color}22` } : { borderColor: "var(--color-line)" }}
            >
              <span
                className="grid size-9 shrink-0 place-items-center rounded-full"
                style={{ background: on ? m.color : `${m.color}33`, color: on ? "#fff" : m.color }}
              >
                <Icon className="size-4" />
              </span>
              <span className="min-w-0">
                <span className="block truncate text-sm text-ink">{m.label}</span>
                <span className="block truncate text-xs text-muted">
                  {on ? "On" : m.allow?.length ? `Allows ${m.allow.join(", ")}` : m.silence ? "Silences all" : "Off"}
                </span>
              </span>
            </button>
          );
        })}
      </div>
      {f?.active && (
        <p className="mt-3 text-xs text-muted">
          Turned on {sources[f.active.source ?? ""] ?? ""} {relativeTime(f.active.since)}. Urgent notifications always come through.
        </p>
      )}

      <Card className="mt-8">
        <div className="flex items-start gap-3">
          <Smartphone className="mt-0.5 size-5 shrink-0 text-gold" />
          <div className="min-w-0 flex-1">
            <p className="text-sm text-ink">Share across devices</p>
            <p className="mt-1 text-xs text-muted">
              {f?.shortcut.configured
                ? `Your iPhone's Focus switches this laptop's (set up ${relativeTime(f.shortcut.created)}).`
                : "Let your iPhone's Focus switch this laptop's, through Shortcuts automations."}
            </p>
          </div>
          <Button size="sm" variant="outline" disabled={act.role !== "admin"} onClick={newToken}>
            {f?.shortcut.configured ? "New token" : "Set up"}
          </Button>
        </div>
      </Card>

      <Dialog open={!!choosing} onOpenChange={(o) => !o && setChoosing(undefined)}>
        <DialogContent>
          <p className="eyebrow">Focus</p>
          <DialogTitle className="mt-3">{choosing?.label}</DialogTitle>
          <DialogDescription>{choosing && describe(choosing)}</DialogDescription>
          <div className="mt-6 grid gap-2">
            {choosing &&
              focusChoices().map((c) => (
                <Button key={c.label} variant="outline" onClick={() => turnOn(choosing, c.body)}>
                  {c.label}
                </Button>
              ))}
          </div>
        </DialogContent>
      </Dialog>

      <Dialog open={!!token} onOpenChange={(o) => !o && setToken(undefined)}>
        <DialogContent>
          <p className="eyebrow">iPhone sync</p>
          <DialogTitle className="mt-3">Your Focus token</DialogTitle>
          <DialogDescription>Shown once. It can only switch Focus; a new one replaces it.</DialogDescription>
          <div className="mt-5 flex items-center gap-2 rounded-xl border border-line bg-bg/60 p-3">
            <code className="min-w-0 flex-1 break-all font-mono text-[0.7rem] text-ink">{token}</code>
            <button aria-label="Copy the token" onClick={() => token && navigator.clipboard?.writeText(token).then(() => act.say("Token copied.", "ok"))}>
              <Copy className="size-4 text-muted" />
            </button>
          </div>
          <ol className="mt-5 list-decimal space-y-2 pl-5 text-xs leading-relaxed text-muted">
            <li>Shortcuts → Automation → New → Focus → pick e.g. Work → "When turning on" → Run immediately.</li>
            <li>
              Add "Get contents of URL": <code className="text-ink">{location.origin}/api/v1/focus/shortcut</code>, method POST.
            </li>
            <li>
              Headers: <code className="text-ink">X-Ivali-Focus-Token</code> = the token. Request body JSON: <code className="text-ink">focus</code> = Work,{" "}
              <code className="text-ink">state</code> = on.
            </li>
            <li>Repeat with "When turning off" and state = off, then for each Focus you use.</li>
          </ol>
          <Button variant="outline" className="mt-5 w-full" onClick={() => setToken(undefined)}>
            <X /> Done
          </Button>
        </DialogContent>
      </Dialog>
    </Section>
  );
}

function describe(m: FocusMode): string {
  const parts: string[] = [];
  if (m.silence) parts.push(m.allow?.length ? `Silences notifications except ${m.allow.join(", ")}` : "Silences notifications");
  if (m.keep_awake) parts.push("keeps the screen on");
  if (m.game_mode) parts.push("turns on game mode");
  if (m.brightness) parts.push(`dims to ${m.brightness}%`);
  if (m.volume !== undefined) parts.push(`sets the volume to ${Math.round(m.volume * 100)}%`);
  if (m.pause_media) parts.push("pauses media");
  if (m.launch?.length) parts.push(`opens ${m.launch.join(", ")}`);
  const s = parts.join(", ") || "Marks you as focused";
  return `${s}. Everything is put back when it ends.`;
}
