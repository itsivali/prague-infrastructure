import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { ApiError } from "@/lib/api";
import { ConfirmDialog } from "./ConfirmDialog";

// Destructive actions (deploy, rollback, restart) are confirmed with the
// operator PIN; the dialog says what will happen, and what went wrong.

function open(onConfirm: (pin: string) => Promise<void>) {
  render(
    <ConfirmDialog
      open
      onOpenChange={() => {}}
      title="Deploy main"
      description="Builds and switches prague to the newest main."
      action="Deploy"
      onConfirm={onConfirm}
    />,
  );
  return {
    pin: screen.getByLabelText("PIN") as HTMLInputElement,
    confirm: screen.getByRole("button", { name: "Deploy" }),
  };
}

describe("ConfirmDialog", () => {
  it("says what will happen", () => {
    open(vi.fn());
    expect(screen.getByText("Builds and switches prague to the newest main.")).toBeInTheDocument();
  });

  it("is enabled only with four digits, and keeps only digits", () => {
    const { pin, confirm } = open(vi.fn());
    expect(confirm).toBeDisabled();
    fireEvent.change(pin, { target: { value: "45a" } });
    expect(pin.value).toBe("45");
    fireEvent.change(pin, { target: { value: "4502" } });
    expect(confirm).toBeEnabled();
  });

  it("sends the PIN", async () => {
    const onConfirm = vi.fn().mockResolvedValue(undefined);
    const { pin, confirm } = open(onConfirm);
    fireEvent.change(pin, { target: { value: "4502" } });
    fireEvent.click(confirm);
    await waitFor(() => expect(onConfirm).toHaveBeenCalledWith("4502"));
  });

  it("says a wrong PIN and clears it", async () => {
    const onConfirm = vi.fn().mockRejectedValue(new ApiError(401, "unauthorized", "PIN required", "r1"));
    const { pin, confirm } = open(onConfirm);
    fireEvent.change(pin, { target: { value: "1111" } });
    fireEvent.click(confirm);
    expect(await screen.findByRole("alert")).toHaveTextContent("Wrong PIN");
    expect(pin.value).toBe("");
  });

  it("says the lockout", async () => {
    const onConfirm = vi.fn().mockRejectedValue(new ApiError(429, "pin_locked", "too many wrong PINs; try again later", "r2"));
    const { pin, confirm } = open(onConfirm);
    fireEvent.change(pin, { target: { value: "1111" } });
    fireEvent.click(confirm);
    expect(await screen.findByRole("alert")).toHaveTextContent("Locked for 15 minutes");
  });

  it("says a busy host", async () => {
    const onConfirm = vi.fn().mockRejectedValue(new ApiError(409, "conflict", "another operation is running", "r3"));
    const { pin, confirm } = open(onConfirm);
    fireEvent.change(pin, { target: { value: "4502" } });
    fireEvent.click(confirm);
    expect(await screen.findByRole("alert")).toHaveTextContent("another operation is running");
  });
});
