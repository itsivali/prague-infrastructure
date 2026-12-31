import type { Tone } from "./status";
import type { Job, Role } from "./types";

// What a panel may do (App.tsx implements it): quick runs a small action
// with the PIN the operator entered in the last five minutes, asking for it
// only when there is none; job always asks for the PIN, starts a job and
// opens its live log; quickJob is a job with the remembered PIN; say shows
// a short notice.
export interface JobRequest {
  title: string;
  description: string;
  action: string;
  danger?: boolean;
  start: (pin: string) => Promise<Job>;
}

export interface Act {
  role?: Role;
  quick: (title: string, run: (pin: string) => Promise<void>) => void;
  job: (p: JobRequest) => void;
  quickJob: (p: JobRequest) => void;
  say: (text: string, tone?: Tone) => void;
}

export const canOperate = (role?: Role) => role === "operator" || role === "admin";
