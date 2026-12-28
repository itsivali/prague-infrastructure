import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError, api } from "./api";

// The app talks only to the API that serves it, over the tailnet socket
// (internal/api/tailnet.go): the caller is Tailscale Serve's identity, so
// reads carry no credentials, and a mutation carries the operator PIN in
// X-Ivali-PIN. Responses are the v1 envelopes (docs/api/openapi.yaml).

function respond(status: number, body: unknown, headers: Record<string, string> = {}) {
  const text = typeof body === "string" ? body : JSON.stringify(body);
  return vi.fn().mockResolvedValue(
    new Response(text, { status, headers: { "Content-Type": "application/json", ...headers } }),
  );
}

afterEach(() => vi.unstubAllGlobals());

describe("api.get", () => {
  it("returns the envelope's data from /api/v1", async () => {
    const fetch = respond(200, { data: { name: "ivali", role: "admin" }, meta: { request_id: "r1" } });
    vi.stubGlobal("fetch", fetch);
    await expect(api.get("/me")).resolves.toEqual({ name: "ivali", role: "admin" });
    const [url, init] = fetch.mock.calls[0];
    expect(url).toBe("/api/v1/me");
    expect(init.method).toBe("GET");
  });

  it("never sends a PIN on a read", async () => {
    const fetch = respond(200, { data: [], meta: { request_id: "r1" } });
    vi.stubGlobal("fetch", fetch);
    await api.get("/jobs");
    expect(new Headers(fetch.mock.calls[0][1].headers).has("X-Ivali-PIN")).toBe(false);
  });

  it("throws the API's error code, message and request id", async () => {
    vi.stubGlobal(
      "fetch",
      respond(401, { error: { code: "unauthorized", message: "this tailnet user is not an operator", request_id: "r2" } }),
    );
    const err = await api.get("/status").catch((e) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect(err).toMatchObject({ status: 401, code: "unauthorized", message: "this tailnet user is not an operator", requestId: "r2" });
  });

  it("turns a non-JSON failure (Serve's 502) into unavailable", async () => {
    vi.stubGlobal("fetch", respond(502, "<html>bad gateway</html>", { "Content-Type": "text/html" }));
    await expect(api.get("/status")).rejects.toMatchObject({ status: 502, code: "unavailable" });
  });

  it("turns a network failure into network", async () => {
    vi.stubGlobal("fetch", vi.fn().mockRejectedValue(new TypeError("Failed to fetch")));
    await expect(api.get("/status")).rejects.toMatchObject({ status: 0, code: "network" });
  });
});

describe("api.post", () => {
  it("sends the PIN and a JSON body", async () => {
    const fetch = respond(202, { data: { id: "j1", kind: "deploy", state: "queued" }, meta: { request_id: "r3" } });
    vi.stubGlobal("fetch", fetch);
    await expect(api.post("/rollbacks", { generation: 49 }, "4321")).resolves.toMatchObject({ id: "j1" });
    const [url, init] = fetch.mock.calls[0];
    const headers = new Headers(init.headers);
    expect(url).toBe("/api/v1/rollbacks");
    expect(init.method).toBe("POST");
    expect(headers.get("X-Ivali-PIN")).toBe("4321");
    expect(headers.get("Content-Type")).toBe("application/json");
    expect(JSON.parse(init.body)).toEqual({ generation: 49 });
  });

  it("sends {} when there is no body", async () => {
    const fetch = respond(202, { data: { id: "j2" }, meta: { request_id: "r4" } });
    vi.stubGlobal("fetch", fetch);
    await api.post("/deployments", undefined, "4321");
    expect(fetch.mock.calls[0][1].body).toBe("{}");
  });

  it("reports the PIN lockout", async () => {
    vi.stubGlobal(
      "fetch",
      respond(429, { error: { code: "pin_locked", message: "too many wrong PINs; try again later", request_id: "r5" } }),
    );
    await expect(api.post("/deployments", undefined, "4321")).rejects.toMatchObject({ status: 429, code: "pin_locked" });
  });
});

// Issue #156: a screenshot comes back as image/jpeg, not an envelope.
describe("api.postBlob", () => {
  it("returns the image and sends the PIN", async () => {
    const fetch = vi.fn().mockResolvedValue(
      new Response(new Uint8Array([0xff, 0xd8, 0xff]), {
        status: 200,
        headers: { "Content-Type": "image/jpeg" },
      }),
    );
    vi.stubGlobal("fetch", fetch);
    const img = await api.postBlob("/laptop/screenshot", "4321");
    expect(img.type).toBe("image/jpeg");
    expect(img.size).toBe(3);
    const [url, init] = fetch.mock.calls[0];
    expect(url).toBe("/api/v1/laptop/screenshot");
    expect(new Headers(init.headers).get("X-Ivali-PIN")).toBe("4321");
    expect(init.body).toBe("{}");
  });

  it("throws the API's error", async () => {
    vi.stubGlobal(
      "fetch",
      respond(503, { error: { code: "unavailable", message: "no graphical session is running on the laptop", request_id: "r6" } }),
    );
    await expect(api.postBlob("/laptop/screenshot", "4321")).rejects.toMatchObject({
      status: 503,
      code: "unavailable",
      message: "no graphical session is running on the laptop",
    });
  });
});
