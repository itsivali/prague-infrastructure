import { LoaderCircle } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogTitle } from "@/components/ui/dialog";
import { ApiError } from "@/lib/api";
import { isPIN } from "@/lib/status";

// Every mutation (deploy, rollback, restart) is confirmed with the operator
// PIN. Five wrong PINs lock PIN actions for 15 minutes (internal/api/tailnet.go).

interface Props {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description: string;
  action: string;
  danger?: boolean;
  onConfirm: (pin: string) => Promise<void>;
}

function explain(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.code === "pin_locked") return "Locked for 15 minutes after five wrong PINs.";
    if (err.status === 401) return "Wrong PIN.";
    if (err.status === 403) return "Your role cannot do this.";
    return err.message;
  }
  return "Something went wrong.";
}

export function ConfirmDialog({ open, onOpenChange, title, description, action, danger, onConfirm }: Props) {
  const [pin, setPin] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const input = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (open) {
      setPin("");
      setError(undefined);
    }
  }, [open]);

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    if (!isPIN(pin) || busy) return;
    setBusy(true);
    setError(undefined);
    try {
      await onConfirm(pin);
      onOpenChange(false);
    } catch (err) {
      setError(explain(err));
      setPin("");
      input.current?.focus();
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent onOpenAutoFocus={(e) => (e.preventDefault(), input.current?.focus())}>
        <p className="eyebrow">Confirm</p>
        <DialogTitle className="mt-3">{title}</DialogTitle>
        <DialogDescription>{description}</DialogDescription>
        <form onSubmit={submit} className="mt-8 space-y-6">
          <label className="block">
            <span className="eyebrow">PIN</span>
            <input
              ref={input}
              aria-label="PIN"
              type="password"
              inputMode="numeric"
              autoComplete="off"
              maxLength={4}
              value={pin}
              onChange={(e) => setPin(e.target.value.replace(/\D/g, "").slice(0, 4))}
              className="mt-3 w-full border-b border-line bg-transparent pb-2 text-center font-display text-4xl tracking-[0.8em] text-ink outline-none transition-colors focus:border-gold"
            />
          </label>
          {error && (
            <p role="alert" className="text-sm text-bad">
              {error}
            </p>
          )}
          <Button type="submit" variant={danger ? "danger" : "default"} className="w-full" disabled={!isPIN(pin) || busy}>
            {busy && <LoaderCircle className="animate-spin" />}
            {action}
          </Button>
        </form>
      </DialogContent>
    </Dialog>
  );
}
