// The v1 API client. The app is served by the API it calls, on the tailnet
// socket: the caller is Tailscale Serve's identity, so a read carries no
// credentials and a mutation carries the operator PIN (X-Ivali-PIN).

const PREFIX = "/api/v1";

export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
    readonly requestId?: string,
  ) {
    super(message);
    this.name = "ApiError";
  }
}

async function call<T>(method: "GET" | "POST" | "PATCH" | "DELETE", path: string, init: RequestInit = {}): Promise<T> {
  let res: Response;
  try {
    res = await fetch(PREFIX + path, { ...init, method, credentials: "same-origin" });
  } catch {
    throw new ApiError(0, "network", "prague is not reachable — is Tailscale on?");
  }
  if (res.status === 204) return undefined as T;
  let body: { data?: T; error?: { code: string; message: string; request_id?: string } } | undefined;
  try {
    body = await res.json();
  } catch {
    body = undefined;
  }
  if (!res.ok || body === undefined) {
    if (body?.error) throw new ApiError(res.status, body.error.code, body.error.message, body.error.request_id);
    throw new ApiError(res.status, "unavailable", `the control plane answered ${res.status}`);
  }
  return body.data as T;
}

// postBlob is a mutation whose answer is a file (the screenshot, #156):
// the body on success, the API's error envelope otherwise.
async function postBlob(path: string, pin: string, payload: unknown = {}): Promise<Blob> {
  let res: Response;
  try {
    res = await fetch(PREFIX + path, {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json", "X-Ivali-PIN": pin },
      body: JSON.stringify(payload),
    });
  } catch {
    throw new ApiError(0, "network", "prague is not reachable — is Tailscale on?");
  }
  if (res.ok) return res.blob();
  let body: { error?: { code: string; message: string; request_id?: string } } | undefined;
  try {
    body = await res.json();
  } catch {
    body = undefined;
  }
  if (body?.error) throw new ApiError(res.status, body.error.code, body.error.message, body.error.request_id);
  throw new ApiError(res.status, "unavailable", `the control plane answered ${res.status}`);
}

function mutate<T>(method: "POST" | "PATCH" | "DELETE", path: string, body: unknown, pin: string) {
  return call<T>(method, path, {
    headers: { Accept: "application/json", "Content-Type": "application/json", "X-Ivali-PIN": pin },
    body: method === "DELETE" ? undefined : JSON.stringify(body ?? {}),
  });
}

export const api = {
  postBlob,
  get: <T>(path: string) => call<T>("GET", path, { headers: { Accept: "application/json" } }),
  post: <T>(path: string, body: unknown, pin: string) => mutate<T>("POST", path, body, pin),
  patch: <T>(path: string, body: unknown, pin: string) => mutate<T>("PATCH", path, body, pin),
  del: (path: string, pin: string) => mutate<void>("DELETE", path, undefined, pin),
};
