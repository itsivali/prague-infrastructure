import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "./App";

// The whole flow against a fake API: the overview reads prague, and a
// deploy confirmed with the PIN opens the new job's live log.

const sha = "bfb74cde9c295a9188dff2d424c055ce8ae9bad1";
const now = new Date().toISOString();
const reads: Record<string, unknown> = {
  "/api/v1/me": { name: "ivali", role: "admin" },
  "/api/v1/health": { healthy: true, status: "healthy", components: { disk: { name: "disk", healthy: true, status: "pass" } } },
  "/api/v1/drift": {
    timestamp: now,
    git_desired_commit: sha,
    git_deployed_commit: sha,
    git_drift: false,
    generation_expected: 50,
    generation_active: 50,
    generation_drift: false,
    services_drift: false,
    overall_drift: false,
  },
  "/api/v1/status": { id: "d", commit_sha: sha, generation: 50, actor: "gitops", source: "reconciler", timestamp: now, state: "succeeded", status: "success" },
  "/api/v1/deployments": [],
  "/api/v1/generations": [{ number: 50, date: now, active: true }],
  "/api/v1/services": [{ name: "sshd.service", active: "active", running: true, enabled: true }],
  "/api/v1/jobs": [],
  "/api/v1/jobs/j-lock": { id: "j-lock", kind: "lock", state: "succeeded", actor: "ivali", created: now },
  "/api/v1/jobs/j-reboot": { id: "j-reboot", kind: "reboot", state: "running", actor: "ivali", created: now },
  "/api/v1/jobs/j-new": { id: "j-new", kind: "deploy", state: "running", actor: "ivali", created: now },
  // Issue #170: the desktop, system information, routines and the repository.
  "/api/v1/system": {
    timestamp: now,
    live: {
      cpu_percent: 12,
      cores: 2,
      load: [0.5, 0.4, 0.3],
      mem_total: 16e9,
      mem_used: 4e9,
      mem_available: 12e9,
      mem_cached: 2e9,
      swap_total: 8e9,
      swap_used: 1e8,
      uptime_seconds: 7300,
      temp_celsius: 51,
      battery: { percent: 97, status: "Charging" },
      disks: [{ mount: "/", total: 2e11, used: 4e10 }],
      processes: [{ pid: 42, name: "firefox", rss: 6e8, mem_percent: 3.8 }],
    },
    about: {
      user: "ivali",
      host: "prague",
      os: "NixOS 26.11 (Zokor)",
      kernel: "7.2.10-zen1 x86_64",
      packages: "1293 (nix-system)",
      shell: "zsh",
      wm: "Hyprland 0.56.2 (Wayland)",
      cpu: "AMD A6-9225",
      gpu: ["AMD Radeon R4"],
    },
  },
  "/api/v1/desktop/controls": { volume: 0.4, muted: false, brightness: 80, media: { player: "spotify", status: "Playing", title: "Says" }, workspace: 1 },
  "/api/v1/desktop/windows": [{ address: "0xa", class: "foot", title: "zsh", workspace: 1, pid: 1, focused: true }],
  "/api/v1/desktop/apps": [{ id: "firefox.desktop", name: "Firefox", comment: "Browse the web" }],
  "/api/v1/routines": [{ name: "focus", description: "Pause media, mute and dim" }],
  "/api/v1/repo": {
    path: "/r",
    branch: "main",
    upstream: "gitlab/main",
    ahead: 0,
    behind: 2,
    head: sha,
    changes: [],
    changed: 0,
    commits: [{ sha, subject: "feat: phone control", author: "Willis", date: now }],
  },
  "/api/v1/repo/checks": ["api-polkit", "prague-only"],
  "/api/v1/focus": {
    modes: [
      { name: "dnd", label: "Do Not Disturb", icon: "do_not_disturb_on", color: "#5e5ce6", silence: true },
      { name: "work", label: "Work", icon: "work", color: "#30b0c7", silence: true, allow: ["slack"], keep_awake: true },
      { name: "sleep", label: "Sleep", icon: "bedtime", color: "#64d2ff", silence: true, brightness: 25 },
    ],
    shortcut: { configured: false },
  },
  "/api/v1/deployments/pending-keep": { pending: null, last: null },
  "/api/v1/schedules": [
    {
      id: "aaaaaaaaaaaa",
      routine: "focus",
      time: "07:00",
      days: [1, 2, 3, 4, 5],
      enabled: true,
      actor: "ivali",
      created: now,
      next: new Date(Date.now() + 3_600_000).toISOString(),
    },
  ],
};

function json(status: number, body: unknown) {
  return Promise.resolve(new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } }));
}

beforeEach(() => {
  Element.prototype.scrollIntoView = vi.fn();
  vi.stubGlobal(
    "EventSource",
    class {
      addEventListener() {}
      close() {}
    },
  );
  vi.stubGlobal(
    "fetch",
    vi.fn((url: string, init: RequestInit) => {
      if (init.method === "POST" && url === "/api/v1/laptop/screenshot") {
        return Promise.resolve(new Response(new Uint8Array([0xff, 0xd8, 0xff]), { status: 200, headers: { "Content-Type": "image/jpeg" } }));
      }
      if (init.method === "POST" && url.startsWith("/api/v1/laptop/")) {
        const kind = url.split("/").pop();
        return json(202, { data: { id: "j-" + kind, kind, state: "queued", actor: "ivali", created: now }, meta: { request_id: "r" } });
      }
      if (init.method === "PATCH" || init.method === "DELETE") {
        const ok = new Headers(init.headers).get("X-Ivali-PIN") === "4502";
        if (!ok) return json(401, { error: { code: "unauthorized", message: "PIN required", request_id: "r" } });
        return init.method === "DELETE" ? Promise.resolve(new Response(null, { status: 204 })) : json(200, { data: {}, meta: { request_id: "r" } });
      }
      if (init.method === "POST") {
        const ok = new Headers(init.headers).get("X-Ivali-PIN") === "4502";
        return ok
          ? json(202, { data: { id: "j-new", kind: "deploy", state: "queued", actor: "ivali", created: now }, meta: { request_id: "r" } })
          : json(401, { error: { code: "unauthorized", message: "PIN required", request_id: "r" } });
      }
      return url in reads
        ? json(200, { data: reads[url], meta: { request_id: "r" } })
        : json(404, { error: { code: "not_found", message: "no", request_id: "r" } });
    }),
  );
});
afterEach(() => vi.unstubAllGlobals());

describe("App", () => {
  it("reads prague into the overview", async () => {
    render(<App />);
    expect(await screen.findByText("ivali · admin")).toBeInTheDocument();
    expect(await screen.findByText(/All systems/)).toBeInTheDocument();
    expect(screen.getAllByText("bfb74cd").length).toBeGreaterThan(0);
  });

  it("deploys with the PIN and opens the job's log", async () => {
    render(<App />);
    await screen.findByText("ivali · admin");
    fireEvent.click(screen.getByRole("button", { name: /Deploy main/ }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("PIN"), { target: { value: "4502" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Deploy" }));
    await waitFor(() => expect(screen.getByText("Job j-new")).toBeInTheDocument());
    expect(screen.getAllByRole("dialog")).toHaveLength(1);
  });

  // Issue #156: the laptop from the phone.
  it("locks the laptop with the PIN", async () => {
    render(<App />);
    await screen.findByText("ivali · admin");
    fireEvent.click(screen.getByRole("button", { name: /Lock/ }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("PIN"), { target: { value: "4502" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Lock" }));
    await waitFor(() => expect(screen.getByText("Job j-lock")).toBeInTheDocument());
  });

  it("shows a screenshot taken with the PIN", async () => {
    render(<App />);
    await screen.findByText("ivali · admin");
    fireEvent.click(screen.getByRole("button", { name: /Screenshot/ }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("PIN"), { target: { value: "4502" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Capture" }));
    const img = await screen.findByAltText("The laptop's screen");
    expect(img.getAttribute("src")).toMatch(/^data:image\/jpeg;base64,/);
  });

  it("goes live from a screenshot, with preview frames", async () => {
    render(<App />);
    await screen.findByText("ivali · admin");
    fireEvent.click(screen.getByRole("button", { name: /Screenshot/ }));
    const confirm = await screen.findByRole("dialog");
    fireEvent.change(within(confirm).getByLabelText("PIN"), { target: { value: "4502" } });
    fireEvent.click(within(confirm).getByRole("button", { name: "Capture" }));
    await screen.findByAltText("The laptop's screen");
    fireEvent.click(screen.getByRole("button", { name: /Go live/ }));
    expect(await screen.findByText("prague, live")).toBeInTheDocument();
    const calls = (fetch as unknown as { mock: { calls: [string, RequestInit][] } }).mock.calls;
    await waitFor(() => expect(calls.some(([u, i]) => u === "/api/v1/laptop/screenshot" && i.body === '{"preview":true}')).toBe(true));
    fireEvent.click(screen.getByRole("button", { name: /Stop live/ }));
    expect(await screen.findByText("prague, just now")).toBeInTheDocument();
  });

  it("lists schedules and adds one with the PIN", async () => {
    render(<App />);
    expect(await screen.findByText(/Weekdays · next/)).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("What to schedule"), { target: { value: "routine:focus" } });
    fireEvent.change(screen.getByLabelText("Time"), { target: { value: "23:30" } });
    const days = screen.getByRole("group", { name: /Days/ });
    fireEvent.click(within(days).getAllByRole("button", { name: "S" })[0]);
    fireEvent.click(screen.getByRole("button", { name: /Schedule$/ }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("PIN"), { target: { value: "4502" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Unlock" }));
    const calls = (fetch as unknown as { mock: { calls: [string, RequestInit][] } }).mock.calls;
    await waitFor(() => expect(calls.some(([u, i]) => u === "/api/v1/schedules" && i.method === "POST")).toBe(true));
    const [, init] = calls.find(([u, i]) => u === "/api/v1/schedules" && i.method === "POST")!;
    expect(JSON.parse(init.body as string)).toEqual({ routine: "focus", time: "23:30", days: [0] });

    fireEvent.click(screen.getByRole("button", { name: "Pause focus at 07:00" }));
    await waitFor(() =>
      expect(calls.some(([u, i]) => u === "/api/v1/schedules/aaaaaaaaaaaa" && i.method === "PATCH" && i.body === '{"enabled":false}')).toBe(true),
    );
  });

  it("turns a Focus on for an hour, like the iPhone", async () => {
    render(<App />);
    fireEvent.click(await screen.findByRole("button", { name: /Allows slack/ }));
    const choose = await screen.findByRole("dialog");
    expect(within(choose).getByText(/except slack/)).toBeInTheDocument();
    fireEvent.click(within(choose).getByRole("button", { name: "For 1 hour" }));
    const pin = await screen.findByRole("dialog");
    fireEvent.change(within(pin).getByLabelText("PIN"), { target: { value: "4502" } });
    fireEvent.click(within(pin).getByRole("button", { name: "Unlock" }));
    const calls = (fetch as unknown as { mock: { calls: [string, RequestInit][] } }).mock.calls;
    await waitFor(() => expect(calls.some(([u, i]) => u === "/api/v1/focus" && i.method === "POST")).toBe(true));
    const [, init] = calls.find(([u, i]) => u === "/api/v1/focus" && i.method === "POST")!;
    expect(JSON.parse(init.body as string)).toEqual({ mode: "work", minutes: 60 });
  });

  it("schedules a Focus window, Sleep 23:00 to 07:00", async () => {
    render(<App />);
    await screen.findByText(/Weekdays · next/);
    await waitFor(() => expect(screen.getByLabelText("What to schedule")).toHaveValue("focus:dnd"));
    fireEvent.change(screen.getByLabelText("What to schedule"), { target: { value: "focus:sleep" } });
    fireEvent.change(screen.getByLabelText("From"), { target: { value: "23:00" } });
    fireEvent.change(screen.getByLabelText("To"), { target: { value: "07:00" } });
    fireEvent.click(screen.getByRole("button", { name: /Schedule$/ }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("PIN"), { target: { value: "4502" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Unlock" }));
    const calls = (fetch as unknown as { mock: { calls: [string, RequestInit][] } }).mock.calls;
    await waitFor(() => expect(calls.some(([u, i]) => u === "/api/v1/schedules" && i.method === "POST")).toBe(true));
    const [, init] = calls.find(([u, i]) => u === "/api/v1/schedules" && i.method === "POST")!;
    expect(JSON.parse(init.body as string)).toEqual({ focus: "sleep", time: "23:00", end: "07:00", days: [] });
  });

  it("asks to keep a risky deploy, and keeps it with the PIN", async () => {
    reads["/api/v1/deployments/pending-keep"] = {
      pending: { commit: "abc1234def", deadline: new Date(Date.now() + 300_000).toISOString(), files: ["ssh/daemon.nix"] },
      last: null,
    };
    try {
      render(<App />);
      expect(await screen.findByText("Keep this deploy?")).toBeInTheDocument();
      expect(screen.getByText(/ssh\/daemon\.nix/)).toBeInTheDocument();
      fireEvent.click(screen.getByRole("button", { name: "Keep it" }));
      const dialog = await screen.findByRole("dialog");
      fireEvent.change(within(dialog).getByLabelText("PIN"), { target: { value: "4502" } });
      fireEvent.click(within(dialog).getByRole("button", { name: "Unlock" }));
      const calls = (fetch as unknown as { mock: { calls: [string, RequestInit][] } }).mock.calls;
      await waitFor(() => expect(calls.some(([u, i]) => u === "/api/v1/deployments/keep" && i.method === "POST")).toBe(true));
    } finally {
      reads["/api/v1/deployments/pending-keep"] = { pending: null, last: null };
    }
  });

  it("says how the last risky deploy ended", async () => {
    reads["/api/v1/deployments/pending-keep"] = { pending: null, last: { commit: "478ff3a9", outcome: "kept", at: now, by: "the phone notification" } };
    try {
      render(<App />);
      expect(await screen.findByText(/^Kept 478ff3a at/)).toBeInTheDocument();
      expect(screen.getByText(/Kept from the phone notification/)).toBeInTheDocument();
    } finally {
      reads["/api/v1/deployments/pending-keep"] = { pending: null, last: null };
    }
  });

  it("asks before rebooting, naming the consequence", async () => {
    render(<App />);
    await screen.findByText("ivali · admin");
    fireEvent.click(screen.getByRole("button", { name: /Reboot/ }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(/unreachable until it is back/)).toBeInTheDocument();
  });

  // Issue #170: fastfetch and live meters.
  it("shows the system like fastfetch", async () => {
    render(<App />);
    expect(await screen.findByText("NixOS 26.11 (Zokor)")).toBeInTheDocument();
    expect(screen.getByText("Hyprland 0.56.2 (Wayland)")).toBeInTheDocument();
    expect(screen.getByRole("meter", { name: "Memory" })).toHaveAttribute("aria-valuenow", "25");
    expect(screen.getByText("feat: phone control")).toBeInTheDocument();
  });

  it("asks for the PIN once, then reuses it for quick controls", async () => {
    render(<App />);
    await screen.findByText("ivali · admin");
    fireEvent.click(await screen.findByRole("button", { name: "Pause" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("PIN"), { target: { value: "4502" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Unlock" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(screen.getByRole("button", { name: "Lock quick controls" })).toBeInTheDocument();

    const posts = () => (fetch as unknown as { mock: { calls: [string, RequestInit][] } }).mock.calls.filter(([, i]) => i.method === "POST").map(([u]) => u);
    fireEvent.click(screen.getByRole("button", { name: "Workspace 3" }));
    await waitFor(() => expect(posts()).toContain("/api/v1/desktop/workspace"));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(posts()).toEqual(["/api/v1/desktop/media/play-pause", "/api/v1/desktop/workspace"]);
  });

  it("always asks for the PIN before running a shell command", async () => {
    render(<App />);
    await screen.findByText("ivali · admin");
    const shell = screen.getByLabelText("Command").closest("form")!;
    fireEvent.change(within(shell).getByLabelText("Command"), { target: { value: "uptime" } });
    fireEvent.click(within(shell).getByRole("button", { name: /Run/ }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(/uptime/)).toBeInTheDocument();
    fireEvent.change(within(dialog).getByLabelText("PIN"), { target: { value: "4502" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Run" }));
    await waitFor(() => expect(screen.getByText("Job j-new")).toBeInTheDocument());
  });

  it("explains a stranger", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => json(401, { error: { code: "unauthorized", message: "this tailnet user is not an operator", request_id: "r" } })),
    );
    render(<App />);
    expect(await screen.findByText(/not an operator/i)).toBeInTheDocument();
  });
});
