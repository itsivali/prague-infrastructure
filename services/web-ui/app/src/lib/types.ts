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
  kind: "deploy" | "rollback" | "restart";
  state: JobState;
  actor: string;
  request_id?: string;
  params?: Record<string, string>;
  created: string;
  started?: string;
  finished?: string;
  error?: string;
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
