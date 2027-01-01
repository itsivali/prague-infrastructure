import { act, renderHook, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "./api";
import { usePoll } from "./usePoll";

// Screens re-read the API every few seconds while the page is visible, keep
// the last good data through a failed read, and refresh on demand.

afterEach(() => vi.useRealTimers());

describe("usePoll", () => {
  it("loads, then re-reads on its interval", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const load = vi.fn().mockResolvedValueOnce(1).mockResolvedValueOnce(2);
    const { result } = renderHook(() => usePoll(load, 5000));
    await waitFor(() => expect(result.current.data).toBe(1));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(5000);
    });
    await waitFor(() => expect(result.current.data).toBe(2));
  });

  it("keeps the last data and reports the error", async () => {
    const load = vi
      .fn()
      .mockResolvedValueOnce(1)
      .mockRejectedValueOnce(new ApiError(0, "network", "down"));
    const { result } = renderHook(() => usePoll(load, 60_000));
    await waitFor(() => expect(result.current.data).toBe(1));
    await act(async () => {
      await result.current.refresh();
    });
    expect(result.current.data).toBe(1);
    expect(result.current.error?.code).toBe("network");
  });
});
