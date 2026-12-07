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

export const primaryButtonClass =
  "rounded-md bg-(--accent) px-3 py-1.5 text-sm font-medium text-(--accent-ink) hover:opacity-90 disabled:opacity-50 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-(--accent)";

export const linkButtonClass = "text-sm text-(--accent) hover:underline disabled:opacity-50";

export const dangerLinkClass = "text-sm text-(--error-ink) hover:underline disabled:opacity-50";

export type Tone = "ok" | "warn" | "error" | "accent" | "neutral";

const tones: Record<Tone, string> = {
  ok: "bg-(--ok-bg) text-(--ok-ink)",
  warn: "bg-(--warn-bg) text-(--warn-ink)",
  error: "bg-(--error-bg) text-(--error-ink)",
  accent: "bg-(--accent-bg) text-(--accent)",
  neutral: "bg-(--surface-2) text-(--ink-2)",
};

/** A small status label. The text carries the meaning; color only reinforces it. */
export function Pill({ tone = "neutral", children, title }: { tone?: Tone; children: ReactNode; title?: string }) {
  return (
    <span title={title} className={`inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-xs font-medium whitespace-nowrap ${tones[tone]}`}>
      {children}
    </span>
  );
}

export function PageHeader({ title, description, action }: { title: string; description?: ReactNode; action?: ReactNode }) {
  return (
    <div className="flex flex-wrap items-end justify-between gap-x-6 gap-y-3">
      <div className="max-w-3xl space-y-1">
        <h1 className="text-xl font-semibold tracking-tight">{title}</h1>
        {description && <p className="text-sm text-(--muted)">{description}</p>}
      </div>
      {action}
    </div>
  );
}

/** A labelled form field. */
export function Field({ label, hint, children, className = "" }: { label: string; hint?: ReactNode; children: ReactNode; className?: string }) {
  return (
    <label className={`block space-y-1 text-sm ${className}`}>
      <span className="block font-medium text-(--ink-2)">{label}</span>
      {children}
      {hint && <span className="block text-xs text-(--muted)">{hint}</span>}
    </label>
  );
}
