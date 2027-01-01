import {
  ClipboardCopy,
  ClipboardPaste,
  Crosshair,
  ExternalLink,
  MessageSquare,
  Pause,
  Play,
  Search,
  SkipBack,
  SkipForward,
  Sun,
  Volume2,
  VolumeX,
  X,
} from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { Empty, Row, Section } from "@/components/parts";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { type Act, canOperate } from "@/lib/act";
import { api } from "@/lib/api";
import type { App, Controls, DesktopWindow } from "@/lib/types";
import { usePoll } from "@/lib/usePoll";
import { cn } from "@/lib/utils";

// The desktop from the phone: media, volume, brightness, workspaces, the
// open windows, the installed apps, and text to the laptop (a notification,
// a URL, the clipboard). Quick actions reuse the PIN for five minutes.
export function DesktopPanel({ index, act }: { index: number; act: Act }) {
  const controls = usePoll(() => api.get<Controls>("/desktop/controls"), 5_000);
  const windows = usePoll(() => api.get<DesktopWindow[]>("/desktop/windows"), 8_000);
  const apps = usePoll(() => api.get<App[]>("/desktop/apps"), 120_000);
  const can = canOperate(act.role);

  // quickly posts and refreshes what the action changes.
  function post(title: string, path: string, body: unknown = {}, after?: () => void) {
    act.quick(title, async (pin) => {
      const out = await api.post<Controls | unknown>(path, body, pin);
      if (out && typeof out === "object" && "muted" in out) controls.refresh();
      after?.();
    });
  }

  const c = controls.data;
  const playing = c?.media?.status === "Playing";

  return (
    <Section id="desktop" index={index} eyebrow="Desktop" title="At your fingertips">
      <Card>
        <p className="eyebrow">Now playing</p>
        <p className="mt-3 truncate font-display text-2xl text-ink">{c?.media?.title || (c?.media ? c.media.player : "Nothing playing")}</p>
        <p className="mt-1 truncate text-sm text-muted">
          {c?.media ? [c.media.artist, c.media.player, c.media.status].filter(Boolean).join(" · ") : "Start something on the laptop to control it here."}
        </p>
        <div className="mt-5 flex items-center gap-2">
          <Button
            size="icon"
            variant="outline"
            aria-label="Previous"
            disabled={!can || !c?.media}
            onClick={() => post("Previous track", "/desktop/media/previous")}
          >
            <SkipBack />
          </Button>
          <Button
            size="icon"
            aria-label={playing ? "Pause" : "Play"}
            disabled={!can || !c?.media}
            onClick={() => post(playing ? "Pause" : "Play", "/desktop/media/play-pause")}
          >
            {playing ? <Pause /> : <Play />}
          </Button>
          <Button size="icon" variant="outline" aria-label="Next" disabled={!can || !c?.media} onClick={() => post("Next track", "/desktop/media/next")}>
            <SkipForward />
          </Button>
        </div>

        <div className="mt-7 space-y-5">
          <Slider
            label="Volume"
            icon={c?.muted ? <VolumeX /> : <Volume2 />}
            value={c?.volume === null || c?.volume === undefined ? undefined : Math.round(c.volume * 100)}
            disabled={!can || c?.volume === null}
            onIcon={() => post(c?.muted ? "Unmute" : "Mute", "/desktop/volume", { muted: !c?.muted })}
            iconLabel={c?.muted ? "Unmute" : "Mute"}
            onCommit={(v) => post(`Volume ${v}%`, "/desktop/volume", { level: v / 100 })}
            muted={c?.muted}
          />
          <Slider
            label="Brightness"
            icon={<Sun />}
            value={c?.brightness ?? undefined}
            min={1}
            disabled={!can || c?.brightness === null}
            onCommit={(v) => post(`Brightness ${v}%`, "/desktop/brightness", { percent: v })}
          />
        </div>
      </Card>

      <div className="mt-8">
        <p className="eyebrow">Workspaces</p>
        <div className="mt-3 flex flex-wrap gap-2">
          {[1, 2, 3, 4, 5, 6, 7, 8, 9].map((n) => (
            <button
              key={n}
              disabled={!can}
              aria-label={`Workspace ${n}`}
              aria-pressed={c?.workspace === n}
              onClick={() => post(`Workspace ${n}`, "/desktop/workspace", { workspace: n }, () => windows.refresh())}
              className={cn(
                "size-10 rounded-full border font-display text-lg transition-colors duration-500 ease-out-soft disabled:opacity-40",
                c?.workspace === n ? "border-gold bg-gold text-bg" : "border-line text-ink hover:border-gold",
              )}
            >
              {n}
            </button>
          ))}
        </div>
      </div>

      <div className="mt-8">
        <p className="eyebrow">Open windows</p>
        <div className="mt-3">
          {(windows.data ?? []).map((w) => (
            <Row key={w.address}>
              <span className="w-6 font-display text-lg text-gold-soft">{w.workspace}</span>
              <span className="min-w-0 flex-1">
                <span className="block truncate text-sm text-ink">{w.title || w.class}</span>
                <span className="block truncate text-xs text-muted">
                  {w.class}
                  {w.focused ? " · focused" : ""}
                </span>
              </span>
              {can && (
                <>
                  <Button
                    size="icon"
                    variant="ghost"
                    aria-label={`Focus ${w.class}`}
                    onClick={() =>
                      post(`Focus ${w.class}`, `/desktop/windows/${w.address}/focus`, {}, () => {
                        windows.refresh();
                        controls.refresh();
                      })
                    }
                  >
                    <Crosshair />
                  </Button>
                  <Button
                    size="icon"
                    variant="ghost"
                    aria-label={`Close ${w.class}`}
                    onClick={() => post(`Close ${w.class}`, `/desktop/windows/${w.address}/close`, {}, () => windows.refresh())}
                  >
                    <X />
                  </Button>
                </>
              )}
            </Row>
          ))}
          {windows.data?.length === 0 && <Empty>No windows open.</Empty>}
          {windows.error && !windows.data && <Empty>The desktop session did not answer.</Empty>}
        </div>
      </div>

      <Apps
        apps={apps.data}
        can={can}
        onLaunch={(a) =>
          post(`Open ${a.name}`, `/desktop/apps/${encodeURIComponent(a.id)}/launch`, {}, () => {
            act.say(`${a.name} is opening`, "ok");
            setTimeout(() => windows.refresh(), 1500);
          })
        }
      />

      <Send act={act} can={can} />
    </Section>
  );
}

function Slider({
  label,
  icon,
  value,
  min = 0,
  disabled,
  onCommit,
  onIcon,
  iconLabel,
  muted,
}: {
  label: string;
  icon: React.ReactNode;
  value?: number;
  min?: number;
  disabled?: boolean;
  onCommit: (v: number) => void;
  onIcon?: () => void;
  iconLabel?: string;
  muted?: boolean;
}) {
  const [draft, setDraft] = useState<number>();
  useEffect(() => setDraft(undefined), [value]);
  const shown = draft ?? value ?? 0;
  const commit = () => draft !== undefined && draft !== value && onCommit(draft);
  return (
    <div className="flex items-center gap-3">
      {onIcon ? (
        <Button size="icon" variant="ghost" aria-label={iconLabel} disabled={disabled} onClick={onIcon} className={muted ? "text-bad" : undefined}>
          {icon}
        </Button>
      ) : (
        <span className="grid size-9 place-items-center text-muted [&_svg]:size-4">{icon}</span>
      )}
      <input
        type="range"
        aria-label={label}
        min={min}
        max={100}
        value={shown}
        disabled={disabled || value === undefined}
        onChange={(e) => setDraft(Number(e.target.value))}
        onPointerUp={commit}
        onKeyUp={commit}
        className="h-1 flex-1 cursor-pointer accent-[var(--color-gold)] disabled:opacity-40"
      />
      <span className="w-10 text-right font-display text-lg text-ink">{value === undefined ? "—" : shown}</span>
    </div>
  );
}

function Apps({ apps, can, onLaunch }: { apps?: App[]; can: boolean; onLaunch: (a: App) => void }) {
  const [q, setQ] = useState("");
  const [all, setAll] = useState(false);
  const shown = useMemo(() => {
    const list = (apps ?? []).filter((a) => !q || `${a.name} ${a.comment ?? ""} ${a.id}`.toLowerCase().includes(q.toLowerCase()));
    return q || all ? list : list.slice(0, 12);
  }, [apps, q, all]);
  return (
    <div className="mt-8">
      <div className="flex items-center justify-between gap-4">
        <p className="eyebrow">Launch an app</p>
        <span className="text-xs text-muted">{apps ? `${apps.length} installed` : "…"}</span>
      </div>
      <label className="mt-3 flex items-center gap-2 border-b border-line pb-2 focus-within:border-gold">
        <Search className="size-4 text-muted" />
        <input
          aria-label="Search apps"
          placeholder="Search apps"
          value={q}
          onChange={(e) => setQ(e.target.value)}
          className="w-full bg-transparent text-sm text-ink outline-none placeholder:text-muted"
        />
      </label>
      <div className="mt-4 grid grid-cols-2 gap-2 sm:grid-cols-3">
        {shown.map((a) => (
          <button
            key={a.id}
            disabled={!can}
            onClick={() => onLaunch(a)}
            className="rounded-2xl border border-line px-4 py-3 text-left transition-colors duration-500 ease-out-soft hover:border-gold disabled:opacity-40"
          >
            <span className="block truncate text-sm text-ink">{a.name}</span>
            <span className="block truncate text-[0.7rem] text-muted">{a.comment || a.id.replace(/\.desktop$/, "")}</span>
          </button>
        ))}
      </div>
      {!q && !all && (apps?.length ?? 0) > 12 && (
        <Button variant="ghost" size="sm" className="mt-3" onClick={() => setAll(true)}>
          Show all {apps?.length}
        </Button>
      )}
      {q && shown.length === 0 && <Empty>No app matches “{q}”.</Empty>}
    </div>
  );
}

function Send({ act, can }: { act: Act; can: boolean }) {
  const [title, setTitle] = useState("");
  const [url, setUrl] = useState("");
  const [text, setText] = useState("");
  const isAdmin = act.role === "admin";
  const field = "w-full border-b border-line bg-transparent pb-2 text-sm text-ink outline-none transition-colors placeholder:text-muted focus:border-gold";

  return (
    <div className="mt-8 grid gap-8 sm:grid-cols-3">
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (!title.trim()) return;
          act.quick("Notify the laptop", async (pin) => {
            await api.post("/desktop/notify", { title: title.trim() }, pin);
            setTitle("");
            act.say("Shown on the laptop", "ok");
          });
        }}
      >
        <p className="eyebrow">Notification</p>
        <input
          aria-label="Notification"
          placeholder="Say something"
          maxLength={120}
          value={title}
          onChange={(e) => setTitle(e.target.value)}
          className={cn(field, "mt-3")}
        />
        <Button type="submit" size="sm" variant="outline" className="mt-3" disabled={!can || !title.trim()}>
          <MessageSquare /> Send
        </Button>
      </form>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          const u = /^https?:\/\//.test(url.trim()) ? url.trim() : `https://${url.trim()}`;
          if (!url.trim()) return;
          act.quick("Open on the laptop", async (pin) => {
            await api.post("/desktop/open", { url: u }, pin);
            setUrl("");
            act.say("Opened in the browser", "ok");
          });
        }}
      >
        <p className="eyebrow">Open a link</p>
        <input aria-label="URL" inputMode="url" placeholder="example.com" value={url} onChange={(e) => setUrl(e.target.value)} className={cn(field, "mt-3")} />
        <Button type="submit" size="sm" variant="outline" className="mt-3" disabled={!can || !url.trim()}>
          <ExternalLink /> Open
        </Button>
      </form>
      <div>
        <p className="eyebrow">Clipboard</p>
        <input aria-label="Clipboard text" placeholder="Text to copy" value={text} onChange={(e) => setText(e.target.value)} className={cn(field, "mt-3")} />
        <div className="mt-3 flex gap-2">
          <Button
            size="sm"
            variant="outline"
            disabled={!can || !text}
            onClick={() =>
              act.quick("Copy to the laptop", async (pin) => {
                await api.post("/desktop/clipboard", { text }, pin);
                act.say("Copied on the laptop", "ok");
              })
            }
          >
            <ClipboardCopy /> Copy
          </Button>
          <Button
            size="sm"
            variant="ghost"
            disabled={!isAdmin}
            onClick={() =>
              act.quick("Read the laptop's clipboard", async (pin) => {
                const r = await api.post<{ text: string }>("/desktop/clipboard/read", {}, pin);
                setText(r.text);
                act.say(r.text ? "Clipboard read" : "The clipboard holds no text", r.text ? "ok" : "warn");
              })
            }
          >
            <ClipboardPaste /> Read
          </Button>
        </div>
      </div>
    </div>
  );
}
