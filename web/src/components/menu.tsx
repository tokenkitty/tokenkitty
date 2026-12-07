import { type KeyboardEvent, type ReactNode, useEffect, useId, useRef, useState } from "react";

export interface MenuItem {
  label: string;
  onSelect: () => void;
  danger?: boolean;
  disabled?: boolean;
  /** A choice among several (menuitemradio): true or false shows whether it is the current one. */
  checked?: boolean;
  /** A heading above this item, starting a new group. */
  group?: string;
}

/**
 * A "⋯" button that opens a short list of actions. Arrow keys move, Enter
 * chooses, Escape or a click outside closes and returns focus to the button.
 */
export function Menu({ label, items, trigger, header }: { label: string; items: MenuItem[]; trigger?: ReactNode; header?: ReactNode }) {
  const [open, setOpen] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const id = useId();

  useEffect(() => {
    if (!open) return;
    list.current?.querySelector<HTMLButtonElement>("button:not(:disabled)")?.focus();
    const away = (e: MouseEvent) => {
      if (!list.current?.contains(e.target as Node) && !button.current?.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("mousedown", away);
    return () => document.removeEventListener("mousedown", away);
  }, [open]);

  function close() {
    setOpen(false);
    button.current?.focus();
  }

  function keys(e: KeyboardEvent) {
    const buttons = Array.from(list.current?.querySelectorAll<HTMLButtonElement>("button:not(:disabled)") ?? []);
    const at = buttons.indexOf(document.activeElement as HTMLButtonElement);
    if (e.key === "Escape") {
      e.preventDefault();
      close();
    } else if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      const step = e.key === "ArrowDown" ? 1 : -1;
      buttons[(at + step + buttons.length) % buttons.length]?.focus();
    } else if (e.key === "Tab") {
      setOpen(false);
    }
  }

  return (
    <div className="relative inline-block text-left">
      <button
        ref={button}
        type="button"
        aria-label={label}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={open ? id : undefined}
        onClick={() => setOpen((o) => !o)}
        onKeyDown={(e) => {
          if (e.key === "ArrowDown") {
            e.preventDefault();
            setOpen(true);
          }
        }}
        className={trigger ? "rounded-full" : "rounded-md p-1.5 text-(--muted) hover:bg-(--surface-2) hover:text-(--ink)"}
      >
        {trigger ?? (
          <svg viewBox="0 0 16 16" className="h-4 w-4" fill="currentColor" aria-hidden="true">
            <circle cx="3.5" cy="8" r="1.25" />
            <circle cx="8" cy="8" r="1.25" />
            <circle cx="12.5" cy="8" r="1.25" />
          </svg>
        )}
      </button>
      {open && (
        <div
          ref={list}
          id={id}
          role="menu"
          aria-label={label}
          onKeyDown={keys}
          className="tk-pop absolute right-0 z-30 mt-1 min-w-40 rounded-xl border border-(--border) bg-(--surface) p-1 shadow-(--shadow-lg)"
        >
          {header && <div className="mb-1 border-b border-(--border) px-2.5 pt-1.5 pb-2">{header}</div>}
          {items.map((item, n) => (
            <div key={item.label}>
              {item.group && (
                <div className={`px-2.5 pt-1.5 pb-1 text-xs font-medium text-(--muted) ${n > 0 ? "mt-1 border-t border-(--border) pt-2" : ""}`}>{item.group}</div>
              )}
              <button
                type="button"
                role={item.checked === undefined ? "menuitem" : "menuitemradio"}
                aria-checked={item.checked}
                disabled={item.disabled}
                onClick={() => {
                  close();
                  item.onSelect();
                }}
                className={`flex w-full items-center justify-between gap-3 rounded-lg px-2.5 py-1.5 text-left text-sm disabled:opacity-50 ${item.danger ? "text-(--error-ink) hover:bg-(--error-bg) focus:bg-(--error-bg)" : "text-(--ink) hover:bg-(--surface-2) focus:bg-(--surface-2)"} focus:outline-none`}
              >
                {item.label}
                {item.checked && (
                  <svg viewBox="0 0 16 16" className="h-3.5 w-3.5 text-(--accent)" fill="none" stroke="currentColor" strokeWidth={2} strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                    <path d="m3.5 8.5 3 3 6-7" />
                  </svg>
                )}
              </button>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

/** Tabs that switch a view; arrow keys move between them. */
export function Tabs<T extends string>({
  label,
  tabs,
  value,
  onChange,
}: {
  label: string;
  tabs: { id: T; label: string }[];
  value: T;
  onChange: (t: T) => void;
}) {
  function keys(e: KeyboardEvent<HTMLDivElement>) {
    if (e.key !== "ArrowRight" && e.key !== "ArrowLeft") return;
    e.preventDefault();
    const i = tabs.findIndex((t) => t.id === value);
    const next = tabs[(i + (e.key === "ArrowRight" ? 1 : -1) + tabs.length) % tabs.length];
    onChange(next.id);
    e.currentTarget.querySelector<HTMLButtonElement>(`[data-tab="${next.id}"]`)?.focus();
  }
  return (
    <div
      role="tablist"
      aria-label={label}
      onKeyDown={keys}
      className="-mx-4 flex gap-1 overflow-x-auto border-b border-(--border) px-4 [scrollbar-width:none] sm:mx-0 sm:px-0"
    >
      {tabs.map((t) => {
        const on = t.id === value;
        return (
          <button
            key={t.id}
            data-tab={t.id}
            role="tab"
            type="button"
            aria-selected={on}
            tabIndex={on ? 0 : -1}
            onClick={() => onChange(t.id)}
            className={`-mb-px shrink-0 border-b-2 px-3 py-2 text-sm whitespace-nowrap transition-colors ${on ? "border-(--accent) font-medium text-(--ink)" : "border-transparent text-(--ink-2) hover:text-(--ink)"}`}
          >
            {t.label}
          </button>
        );
      })}
    </div>
  );
}
