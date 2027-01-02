// The v1 payloads the app reads (docs/api/openapi.yaml; field names from
// internal/operations/types.go).

export type Role = "viewer" | "operator" | "admin";

export interface Identity {
  name: string;
  role: Role;
}

export interface Component {
  name: string;
  healthy: boolean;
  status: string;
  message?: string;
}

export interface Health {
  timestamp?: string;
  healthy: boolean;
  status: string;
  components?: Record<string, Component>;
  nixos_generation?: number;
  git_commit?: string;
  uptime?: string;
}

export interface Drift {
  timestamp: string;
  git_desired_commit: string;
  git_deployed_commit: string;
  git_drift: boolean;
  generation_expected: number;
  generation_active: number;
  generation_drift: boolean;
  services_drift: boolean;
  drifted_services?: string[];
  overall_drift: boolean;
}

export interface Deployment {
  id: string;
  commit_sha: string;
  previous_sha?: string;
  generation: number;
  previous_generation?: number;
  actor: string;
  source: string;
  timestamp: string;
  state: string;
  status: string;
  error?: string;
  health_result?: string;
  duration?: string;
  changelog?: string;
  branch?: string;
}

export interface Generation {
  number: number;
  date: string;
  kernel?: string;
  configuration?: string;
  active: boolean;
}

export interface Service {
  name: string;
  active: string;
  running: boolean;
  enabled: boolean;
  sub_state?: string;
  message?: string;
}

export type JobState = "queued" | "running" | "succeeded" | "failed" | "interrupted";

export interface Job {
  id: string;
  kind: "deploy" | "rollback" | "restart" | "lock" | "reboot" | "poweroff" | "shell" | "routine" | "fetch" | "pull" | "check";
  state: JobState;
  actor: string;
  request_id?: string;
  params?: Record<string, string>;
  created: string;
  started?: string;
  finished?: string;
  error?: string;
  result?: unknown;
}

// A session command's result (shell, routine, fetch, pull, check).
export interface CommandResult {
  exit_code: number;
  output: string;
  unit: string;
}

// GET /system (internal/operations/sysinfo.go).
export interface SystemInfo {
  timestamp: string;
  live: {
    cpu_percent: number;
    cores: number;
    load: [number, number, number];
    mem_total: number;
    mem_used: number;
    mem_available: number;
    mem_cached: number;
    swap_total: number;
    swap_used: number;
    uptime_seconds: number;
    temp_celsius: number | null;
    battery: { percent: number; status: string; watts?: number } | null;
    disks: { mount: string; total: number; used: number }[] | null;
    processes: { pid: number; name: string; rss: number; mem_percent: number }[] | null;
  };
  about: {
    user: string;
    host: string;
    os: string;
    kernel: string;
    packages: string;
    shell: string;
    wm: string;
    cpu: string;
    gpu: string[];
    theme?: string;
    icons?: string;
    font?: string;
    cursor?: string;
    locale?: string;
  } | null;
}

export interface App {
  id: string;
  name: string;
  comment?: string;
  icon?: string;
  categories?: string[];
}

export interface DesktopWindow {
  address: string;
  class: string;
  title: string;
  workspace: number;
  pid: number;
  focused: boolean;
}

export interface Controls {
  volume: number | null;
  muted: boolean;
  brightness: number | null;
  media: { player: string; status: string; artist?: string; title?: string } | null;
  workspace?: number;
}

export interface Routine {
  name: string;
  description?: string;
}

// A routine run at a time of day (the laptop's local time) on weekdays
// (0 Sunday … 6 Saturday; none: every day).
export interface Schedule {
  id: string;
  routine?: string;
  focus?: string;
  time: string;
  end?: string;
  days?: number[];
  enabled: boolean;
  actor: string;
  created: string;
  last_run?: string;
  last_job?: string;
  last_error?: string;
  next?: string;
}

export interface RepoStatus {
  path: string;
  branch: string;
  upstream?: string;
  ahead: number;
  behind: number;
  head: string;
  changes: { status: string; path: string }[];
  changed: number;
  commits: { sha: string; subject: string; author: string; date: string }[];
  fetched_at?: string;
}

export interface JobEvent {
  id: string;
  type: "job.updated" | "job.log";
  source?: string;
  timestamp: string;
  severity?: "info" | "warn" | "error" | "critical";
  message: string;
  metadata?: Record<string, string>;
}

// Focus modes, iPhone style (GET /api/v1/focus).
export interface FocusMode {
  name: string;
  label: string;
  icon: string;
  color: string;
  silence: boolean;
  allow?: string[];
  keep_awake?: boolean;
  game_mode?: boolean;
  brightness?: number;
  volume?: number;
  pause_media?: boolean;
  launch?: string[];
}

export interface FocusState {
  mode: string;
  since?: string;
  until?: string;
  by?: string;
  source?: "app" | "laptop" | "shortcut" | "schedule";
}

export interface FocusStatus {
  modes: FocusMode[];
  active?: FocusState;
  warnings?: string[];
  shortcut: { configured: boolean; created?: string };
}

// A deploy that changed access settings, waiting to be kept (keep-or-revert).
export interface PendingKeep {
  commit: string;
  deadline: string;
  files: string[];
}

// How the last one ended, shown for an hour.
export interface KeepOutcome {
  commit: string;
  outcome: "kept" | "rolled_back";
  at: string;
  by?: string;
}

export interface KeepStatus {
  pending: PendingKeep | null;
  last: KeepOutcome | null;
}
