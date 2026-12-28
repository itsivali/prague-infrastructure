import { act, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { JobLog } from "./JobLog";

// After a mutation the app opens the job: its state from GET /jobs/{id} and
// its log lines live from the job's Server-Sent Events.

class FakeEventSource {
  static last: FakeEventSource;
  listeners: Record<string, ((e: MessageEvent) => void)[]> = {};
  closed = false;
  constructor(readonly url: string) {
    FakeEventSource.last = this;
  }
  addEventListener(type: string, fn: (e: MessageEvent) => void) {
    (this.listeners[type] ??= []).push(fn);
  }
  emit(type: string, data: unknown) {
    for (const fn of this.listeners[type] ?? []) fn(new MessageEvent(type, { data: JSON.stringify(data) }));
  }
  close() {
    this.closed = true;
  }
}

afterEach(() => vi.unstubAllGlobals());

describe("JobLog", () => {
  it("shows the job and streams its log", async () => {
    // Current Chrome's scrollIntoView returns a Promise: an effect that
    // returns it hands React a cleanup that is not a function (a blank page
    // on the second log line).
    Element.prototype.scrollIntoView = vi.fn(() => Promise.resolve()) as unknown as typeof Element.prototype.scrollIntoView;
    vi.stubGlobal("EventSource", FakeEventSource);
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        new Response(
          JSON.stringify({
            data: { id: "9d9d0001", kind: "deploy", state: "running", actor: "ivali", created: new Date().toISOString() },
            meta: { request_id: "r" },
          }),
          { status: 200 },
        ),
      ),
    );
    const { unmount } = render(<JobLog jobId="9d9d0001" onClose={() => {}} />);
    expect(await screen.findByText("running")).toBeInTheDocument();
    expect(FakeEventSource.last.url).toBe("/api/v1/events?job=9d9d0001");
    act(() => FakeEventSource.last.emit("job.log", { id: "1", type: "job.log", timestamp: "", message: "building step 1" }));
    act(() => FakeEventSource.last.emit("job.log", { id: "2", type: "job.log", timestamp: "", message: "building step 2" }));
    expect(screen.getByText("building step 1")).toBeInTheDocument();
    expect(screen.getByText("building step 2")).toBeInTheDocument();
    unmount();
    expect(FakeEventSource.last.closed).toBe(true);
  });
});
