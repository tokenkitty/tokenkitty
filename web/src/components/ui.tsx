import type { ButtonHTMLAttributes, ReactNode, SelectHTMLAttributes } from "react";

// The design system's small pieces. Colors are theme tokens (src/index.css);
// type sizes: 20 page title, 16 section, 14 body, 12 meta.

export function Card({
  title,
  description,
  action,
  children,
  flush = false,
}: {
  title?: string;
  description?: ReactNode;
  action?: ReactNode;
  children: ReactNode;
  /** No inner padding below the header, for tables and lists that run edge to edge. */
  flush?: boolean;
}) {
  return (
    <section className="rounded-xl border border-(--border) bg-(--surface) shadow-(--shadow-sm)">
      {(title || action) && (
        <div className={`flex flex-wrap items-start justify-between gap-x-4 gap-y-2 px-4 pt-4 sm:px-5 ${flush ? "pb-3" : ""}`}>
          <div className="min-w-0 space-y-0.5">
            {title && <h2 className="text-[15px] font-semibold text-(--ink)">{title}</h2>}
            {description && <p className="text-sm text-(--muted)">{description}</p>}
          </div>
          {action}
        </div>
      )}
      <div className={flush ? "" : `px-4 pb-4 sm:px-5 ${title || action ? "pt-3" : "pt-4"}`}>{children}</div>
    </section>
  );
}

export function Notice({ children, tone = "warn" }: { children: ReactNode; tone?: "warn" | "info" | "error" }) {
  const style = { warn: "bg-(--warn-bg) text-(--warn-ink)", info: "bg-(--accent-bg) text-(--ink-2)", error: "bg-(--error-bg) text-(--error-ink)" }[
    tone
  ];
  return (
    <p role="status" className={`flex gap-2 rounded-lg px-3 py-2.5 text-sm ${style}`}>
      <span aria-hidden="true" className="select-none">
        {tone === "info" ? "ℹ" : "⚠"}
      </span>
      <span>{children}</span>
    </p>
  );
}

export function Skeleton({ className = "h-4 w-full" }: { className?: string }) {
  return <span aria-hidden="true" className={`tk-skeleton block rounded-md ${className}`} />;
}

/** A placeholder shaped like content while it loads. `label` is read by screen readers. */
export function Loading({ label = "Loading…", rows = 3 }: { label?: string; rows?: number }) {
  return (
    <div role="status" aria-live="polite" className="space-y-3 py-2">
      <span className="sr-only">{label}</span>
      {Array.from({ length: rows }, (_, i) => (
        <Skeleton key={i} className={`h-4 ${["w-full", "w-11/12", "w-4/5", "w-2/3"][i % 4]}`} />
      ))}
    </div>
  );
}

export function ErrorText({ error }: { error: unknown }) {
  const message = error instanceof Error ? error.message : "Something went wrong.";
  return (
    <p role="alert" className="rounded-lg bg-(--error-bg) px-3 py-2.5 text-sm text-(--error-ink)">
      Could not load this: {message}
    </p>
  );
}

export function Empty({ children, title, icon, action }: { children: ReactNode; title?: string; icon?: ReactNode; action?: ReactNode }) {
  return (
    <div className="flex flex-col items-center px-4 py-10 text-center">
      {icon && <span className="mb-3 rounded-full bg-(--surface-2) p-3 text-(--muted)">{icon}</span>}
      {title && <p className="font-medium text-(--ink)">{title}</p>}
      <p className={`max-w-md text-sm text-(--muted) ${title ? "mt-1" : ""}`}>{children}</p>
      {action && <div className="mt-4">{action}</div>}
    </div>
  );
}

const base =
  "inline-flex items-center justify-center gap-1.5 rounded-lg font-medium whitespace-nowrap transition-colors disabled:pointer-events-none disabled:opacity-50";

export const buttonClass = `${base} border border-(--border) bg-(--surface) px-3 py-1.5 text-sm text-(--ink) shadow-(--shadow-sm) hover:bg-(--surface-2)`;

export const primaryButtonClass = `${base} bg-(--accent) px-3 py-1.5 text-sm text-(--accent-ink) shadow-(--shadow-sm) hover:brightness-110`;

export const dangerButtonClass = `${base} bg-(--error-ink) px-3 py-1.5 text-sm text-white shadow-(--shadow-sm) hover:brightness-110`;

export const ghostButtonClass = `${base} px-2 py-1.5 text-sm text-(--ink-2) hover:bg-(--surface-2) hover:text-(--ink)`;

export const linkButtonClass = "text-sm font-medium text-(--accent) hover:underline disabled:opacity-50";

export const dangerLinkClass = "text-sm font-medium text-(--error-ink) hover:underline disabled:opacity-50";

export const inputClass =
  "rounded-lg border border-(--border) bg-(--surface) px-2.5 py-1.5 text-sm text-(--ink) shadow-(--shadow-sm) placeholder:text-(--muted) hover:border-(--axis) focus-visible:border-(--accent) disabled:opacity-60";

type ButtonProps = ButtonHTMLAttributes<HTMLButtonElement> & { variant?: "primary" | "secondary" | "danger" | "ghost" };

export function Button({ variant = "secondary", className = "", type = "button", ...rest }: ButtonProps) {
  const v = { primary: primaryButtonClass, secondary: buttonClass, danger: dangerButtonClass, ghost: ghostButtonClass }[variant];
  return <button type={type} className={`${v} ${className}`} {...rest} />;
}

/** A native select, styled: keeps the platform's keyboard and screen reader behavior. */
export function Select({ className = "", children, ...rest }: SelectHTMLAttributes<HTMLSelectElement>) {
  return (
    <span className={`relative inline-flex ${className.includes("w-full") ? "w-full" : ""}`}>
      <select className={`${inputClass} appearance-none pr-8 ${className}`} {...rest}>
        {children}
      </select>
      <svg
        aria-hidden="true"
        viewBox="0 0 16 16"
        className="pointer-events-none absolute top-1/2 right-2.5 h-3.5 w-3.5 -translate-y-1/2 text-(--muted)"
        fill="none"
        stroke="currentColor"
        strokeWidth={1.75}
        strokeLinecap="round"
        strokeLinejoin="round"
      >
        <path d="m4 6 4 4 4-4" />
      </svg>
    </span>
  );
}

/** A row of mutually exclusive buttons, e.g. a measure or a filter. */
export function Segmented<T extends string>({
  label,
  value,
  options,
  onChange,
  size = "sm",
}: {
  label: string;
  value: T;
  options: readonly (readonly [T, string])[];
  onChange: (v: T) => void;
  size?: "xs" | "sm";
}) {
  return (
    <div role="group" aria-label={label} className={`inline-flex rounded-lg bg-(--surface-2) p-0.5 ${size === "xs" ? "text-xs" : "text-sm"}`}>
      {options.map(([id, text]) => (
        <button
          key={id}
          type="button"
          aria-pressed={value === id}
          onClick={() => onChange(id)}
          className={`rounded-md px-2.5 py-1 transition-colors ${value === id ? "bg-(--surface) font-medium text-(--ink) shadow-(--shadow-sm)" : "text-(--ink-2) hover:text-(--ink)"}`}
        >
          {text}
        </button>
      ))}
    </div>
  );
}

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
        <h1 className="text-xl font-semibold text-(--ink)">{title}</h1>
        {description && <p className="text-sm text-(--muted)">{description}</p>}
      </div>
      {action}
    </div>
  );
}

/** A labelled form field. */
export function Field({ label, hint, children, className = "" }: { label: string; hint?: ReactNode; children: ReactNode; className?: string }) {
  return (
    <label className={`block space-y-1.5 text-sm ${className}`}>
      <span className="block font-medium text-(--ink)">{label}</span>
      {children}
      {hint && <span className="block text-xs text-(--muted)">{hint}</span>}
    </label>
  );
}

/** Table cell classes, so every table lines up the same way. */
export const table = {
  wrap: "relative overflow-x-auto",
  table: "w-full text-sm",
  headRow: "border-y border-(--border) bg-(--page) text-left text-xs font-medium text-(--muted)",
  th: "px-4 py-2 font-medium whitespace-nowrap first:pl-4 sm:first:pl-5 last:pr-4 sm:last:pr-5",
  row: "border-b border-(--border) transition-colors last:border-0 hover:bg-(--page)",
  td: "px-4 py-2.5 first:pl-4 sm:first:pl-5 last:pr-4 sm:last:pr-5",
  num: "text-right tabular-nums",
};
