import type { ReactNode } from "react";

export function Card({ title, action, children }: { title?: string; action?: ReactNode; children: ReactNode }) {
  return (
    <section className="rounded-lg border border-(--border) bg-(--surface) p-4">
      {(title || action) && (
        <div className="mb-3 flex items-center justify-between gap-2">
          {title && <h2 className="text-sm font-semibold text-(--ink-2)">{title}</h2>}
          {action}
        </div>
      )}
      {children}
    </section>
  );
}

export function Notice({ children }: { children: ReactNode }) {
  return (
    <p role="status" className="rounded-md bg-(--warn-bg) px-3 py-2 text-sm text-(--warn-ink)">
      <span aria-hidden="true">⚠ </span>
      {children}
    </p>
  );
}

export function Loading({ label = "Loading…" }: { label?: string }) {
  return <p className="py-8 text-center text-sm text-(--muted)">{label}</p>;
}

export function ErrorText({ error }: { error: unknown }) {
  const message = error instanceof Error ? error.message : "Something went wrong.";
  return (
    <p role="alert" className="py-4 text-sm text-(--error-ink)">
      Could not load this report: {message}
    </p>
  );
}

export function Empty({ children }: { children: ReactNode }) {
  return <p className="py-8 text-center text-sm text-(--muted)">{children}</p>;
}

export const buttonClass =
  "rounded-md border border-(--border) bg-(--surface) px-3 py-1.5 text-sm text-(--ink) hover:bg-(--surface-2) focus-visible:outline-2 focus-visible:outline-(--accent)";

export const inputClass =
  "rounded-md border border-(--border) bg-(--surface) px-2 py-1.5 text-sm text-(--ink) focus-visible:outline-2 focus-visible:outline-(--accent)";
