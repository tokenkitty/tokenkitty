import { createContext, type ReactNode, useCallback, useContext, useRef, useState } from "react";

// Short confirmations ("Budget saved") and failures, announced to screen readers.

type Kind = "ok" | "error";
interface Toast {
  id: number;
  kind: Kind;
  text: string;
}

const ToastContext = createContext<(text: string, kind?: Kind) => void>(() => {});

export function ToastProvider({ children }: { children: ReactNode }) {
  const [toasts, setToasts] = useState<Toast[]>([]);
  const next = useRef(1);

  const show = useCallback((text: string, kind: Kind = "ok") => {
    const id = next.current++;
    setToasts((t) => [...t.slice(-2), { id, kind, text }]);
    window.setTimeout(() => setToasts((t) => t.filter((x) => x.id !== id)), kind === "error" ? 7000 : 3500);
  }, []);

  return (
    <ToastContext.Provider value={show}>
      {children}
      <div aria-live="polite" className="pointer-events-none fixed inset-x-0 bottom-0 z-50 flex flex-col items-center gap-2 p-4 sm:items-end">
        {toasts.map((t) => (
          <div
            key={t.id}
            role={t.kind === "error" ? "alert" : "status"}
            className="tk-slide pointer-events-auto flex max-w-sm items-start gap-2.5 rounded-xl border border-(--border) bg-(--surface) px-4 py-3 text-sm text-(--ink) shadow-(--shadow-lg)"
          >
            <span
              aria-hidden="true"
              className={`mt-0.5 h-2 w-2 shrink-0 rounded-full ${t.kind === "error" ? "bg-(--error-ink)" : "bg-(--ok-ink)"}`}
            />
            <span className="flex-1">{t.text}</span>
            <button
              type="button"
              aria-label="Dismiss"
              className="-mr-1 rounded p-0.5 text-(--muted) hover:text-(--ink)"
              onClick={() => setToasts((all) => all.filter((x) => x.id !== t.id))}
            >
              ×
            </button>
          </div>
        ))}
      </div>
    </ToastContext.Provider>
  );
}

/** toast("Saved") or toast("Could not save: …", "error"). */
export function useToast() {
  return useContext(ToastContext);
}
