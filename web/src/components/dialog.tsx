import { createContext, type FormEvent, type ReactNode, useCallback, useContext, useEffect, useId, useRef, useState } from "react";
import { Button, inputClass } from "./ui";

// Dialogs on the native <dialog> element: the browser traps focus, closes on
// Escape and returns focus to the opener.

interface DialogProps {
  open: boolean;
  onClose: () => void;
  title: string;
  description?: ReactNode;
  children: ReactNode;
  /** Buttons along the bottom. */
  footer?: ReactNode;
  size?: "sm" | "md" | "lg";
}

export function Dialog({ open, onClose, title, description, children, footer, size = "md" }: DialogProps) {
  const ref = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  const descId = useId();

  useEffect(() => {
    const d = ref.current;
    if (!d || !open) return;
    // the opener gets focus back, also when the dialog is unmounted on close
    const opener = document.activeElement as HTMLElement | null;
    if (!d.open) d.showModal();
    // first a marked element, else the first field or button in the content
    const first =
      d.querySelector<HTMLElement>("[data-autofocus]") ??
      d.querySelector<HTMLElement>("input:not([type=hidden]):not(:disabled), select:not(:disabled), textarea, button:not(:disabled)");
    first?.focus();
    return () => {
      if (d.open) d.close();
      opener?.focus();
    };
  }, [open]);

  const width = { sm: "max-w-md", md: "max-w-xl", lg: "max-w-2xl" }[size];
  return (
    <dialog
      ref={ref}
      aria-labelledby={titleId}
      aria-describedby={description ? descId : undefined}
      // Escape: closing is up to the owner. There is no onClose on the element on purpose: closing
      // it in the effect cleanup fires "close" later, which must not close the next dialog.
      onCancel={(e) => {
        e.preventDefault();
        onClose();
      }}
      // a click on the backdrop lands on the dialog element itself
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
      className={`m-auto w-[calc(100%-2rem)] ${width} rounded-2xl border border-(--border) bg-(--surface) p-0 text-(--ink) shadow-(--shadow-lg)`}
    >
      {open && (
        <div className="relative flex max-h-[85vh] flex-col">
          <div className="pt-5 pr-12 pl-5">
            <div className="space-y-1">
              <h2 id={titleId} className="text-base font-semibold">
                {title}
              </h2>
              {description && (
                <p id={descId} className="text-sm text-(--muted)">
                  {description}
                </p>
              )}
            </div>
          </div>
          <div className="overflow-y-auto px-5 py-4">{children}</div>
          {footer && <div className="flex flex-wrap justify-end gap-2 border-t border-(--border) bg-(--page) px-5 py-3">{footer}</div>}
          <button
            type="button"
            aria-label="Close"
            onClick={onClose}
            className="absolute top-3.5 right-3.5 rounded-md p-1.5 text-(--muted) hover:bg-(--surface-2) hover:text-(--ink)"
          >
            <svg
              viewBox="0 0 16 16"
              className="h-4 w-4"
              fill="none"
              stroke="currentColor"
              strokeWidth={1.75}
              strokeLinecap="round"
              aria-hidden="true"
            >
              <path d="m4 4 8 8M12 4l-8 8" />
            </svg>
          </button>
        </div>
      )}
    </dialog>
  );
}

export interface ConfirmOptions {
  title: string;
  body?: ReactNode;
  confirmLabel?: string;
  danger?: boolean;
}

export interface PromptOptions {
  title: string;
  body?: ReactNode;
  label: string;
  initial?: string;
  confirmLabel?: string;
}

interface Asks {
  confirm: (o: ConfirmOptions) => Promise<boolean>;
  prompt: (o: PromptOptions) => Promise<string | null>;
}

// without a provider (tests, server rendering) nothing is confirmed
const AskContext = createContext<Asks>({ confirm: async () => false, prompt: async () => null });

/** Confirmation and single-value prompts in dialogs, instead of window.confirm and window.prompt. */
export function AskProvider({ children }: { children: ReactNode }) {
  const [ask, setAsk] = useState<
    | { kind: "confirm"; o: ConfirmOptions; resolve: (v: boolean) => void }
    | { kind: "prompt"; o: PromptOptions; resolve: (v: string | null) => void }
    | null
  >(null);
  const [value, setValue] = useState("");

  const confirm = useCallback((o: ConfirmOptions) => new Promise<boolean>((resolve) => setAsk({ kind: "confirm", o, resolve })), []);
  const prompt = useCallback(
    (o: PromptOptions) =>
      new Promise<string | null>((resolve) => {
        setValue(o.initial ?? "");
        setAsk({ kind: "prompt", o, resolve });
      }),
    [],
  );

  function finish(ok: boolean) {
    if (!ask) return;
    if (ask.kind === "confirm") ask.resolve(ok);
    else ask.resolve(ok && value.trim() ? value.trim() : null);
    setAsk(null);
  }

  function submit(e: FormEvent) {
    e.preventDefault();
    finish(true);
  }

  const o = ask?.o;
  return (
    <AskContext.Provider value={{ confirm, prompt }}>
      {children}
      <Dialog
        open={ask !== null}
        onClose={() => finish(false)}
        title={o?.title ?? ""}
        size="sm"
        footer={
          <>
            <Button data-autofocus={ask?.kind === "confirm" && ask.o.danger ? "" : undefined} onClick={() => finish(false)}>
              Cancel
            </Button>
            <Button
              variant={ask?.kind === "confirm" && ask.o.danger ? "danger" : "primary"}
              onClick={() => finish(true)}
              disabled={ask?.kind === "prompt" && !value.trim()}
              data-autofocus={ask?.kind === "confirm" && !ask.o.danger ? "" : undefined}
            >
              {o?.confirmLabel ?? "OK"}
            </Button>
          </>
        }
      >
        {o?.body && <div className="text-sm text-(--ink-2)">{o.body}</div>}
        {ask?.kind === "prompt" && (
          <form onSubmit={submit} className={o?.body ? "mt-3" : ""}>
            <label className="block space-y-1.5 text-sm">
              <span className="block font-medium">{ask.o.label}</span>
              <input data-autofocus="" className={`${inputClass} w-full`} value={value} onChange={(e) => setValue(e.target.value)} />
            </label>
          </form>
        )}
      </Dialog>
    </AskContext.Provider>
  );
}

export function useAsk(): Asks {
  return useContext(AskContext);
}
