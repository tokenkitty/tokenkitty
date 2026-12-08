import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useEffect, useRef, useState } from "react";
import { api, ApiError, type Me } from "../lib/api";
import { MoonIcon, SunIcon } from "../components/icons";
import { Button, Field, inputClass, primaryButtonClass } from "../components/ui";
import { useTheme } from "../lib/theme";

/** The ways to sign in that the server offers. */
export interface AuthMethods {
  password: boolean;
  oidc: { name: string; start: string } | null;
}

/** Explains why a sign-in through the identity provider ended back here (?sso=...). */
export function ssoMessage(code: string, name: string): string {
  switch (code) {
    case "":
      return "";
    case "denied":
      return `Sign-in with ${name} was cancelled.`;
    case "expired":
      return "That sign-in took too long or was started in another tab. Try again.";
    case "unverified":
      return `${name} did not confirm your email address, so it can't be matched to an account.`;
    case "no_account":
      return "There is no Tokenkitty account for your email yet. Ask an admin to create one.";
    case "unavailable":
      return `${name} could not be reached. Try again in a moment.`;
    default:
      return `Sign-in with ${name} failed. Try again, or ask an admin to check the server log.`;
  }
}

/** Reads ?sso= once and removes it, so a reload or later sign-in starts clean. */
function takeSSOError(): string {
  if (typeof window === "undefined") return "";
  const url = new URL(window.location.href);
  const code = url.searchParams.get("sso") ?? "";
  if (code || url.pathname === "/login") window.history.replaceState(null, "", "/");
  return code;
}

export default function Login({ ssoError }: { ssoError?: string } = {}) {
  const client = useQueryClient();
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [ssoCode] = useState(() => ssoError ?? takeSSOError());
  const { dark, setTheme } = useTheme();
  const methods = useQuery({ queryKey: ["auth-methods"], queryFn: () => api<AuthMethods>("/api/v1/auth/methods"), retry: false });
  const sso = methods.data?.oidc ?? null;
  const emailRef = useRef<HTMLInputElement>(null);
  // the password form takes focus only when it is the way in; with single sign-on the button comes first
  useEffect(() => {
    if (!methods.isPending && !sso) emailRef.current?.focus();
  }, [methods.isPending, sso]);
  const login = useMutation({
    mutationFn: () => api<Pick<Me, "user">>("/api/v1/auth/login", { method: "POST", body: JSON.stringify({ email, password }) }),
    onSuccess: () => client.invalidateQueries(),
  });

  function submit(e: FormEvent) {
    e.preventDefault();
    login.mutate();
  }

  let error = "";
  if (login.error instanceof ApiError) {
    error =
      login.error.code === "invalid_credentials"
        ? "Email or password is wrong."
        : login.error.code === "rate_limited"
          ? "Too many failed sign-ins. Wait a few minutes and try again."
          : login.error.message;
  } else if (login.error) {
    error = "Could not reach the server.";
  }
  // a failed sign-in through the provider, until a password attempt replaces it
  const ssoFailure = login.isIdle ? ssoMessage(ssoCode, sso?.name ?? "your identity provider") : "";

  return (
    <main className="relative flex min-h-screen flex-col items-center justify-center bg-(--page) px-4 py-12">
      <button
        type="button"
        onClick={() => setTheme(dark ? "light" : "dark")}
        aria-label={dark ? "Switch to light mode" : "Switch to night mode"}
        title={dark ? "Light mode" : "Night mode"}
        className="absolute top-4 right-4 rounded-lg p-2 text-(--ink-2) hover:bg-(--surface-2) hover:text-(--ink)"
      >
        {dark ? <SunIcon /> : <MoonIcon />}
      </button>
      <div className="w-full max-w-sm">
        <div className="mb-6 flex flex-col items-center text-center">
          <img src="/favicon.svg" alt="" width={48} height={48} />
          <h1 className="mt-4 text-xl font-semibold">Sign in to Tokenkitty</h1>
          <p className="mt-1 text-sm text-(--muted)">What your AI coding agents cost, in one place.</p>
        </div>
        <form onSubmit={submit} className="space-y-4 rounded-2xl border border-(--border) bg-(--surface) p-6 shadow-(--shadow-lg)">
          {ssoFailure && (
            <p role="alert" className="rounded-lg bg-(--error-bg) px-3 py-2 text-sm text-(--error-ink)">
              {ssoFailure}
            </p>
          )}
          {sso && (
            <>
              <a href={sso.start} className={`${primaryButtonClass} w-full py-2`}>
                Continue with {sso.name}
              </a>
              <div className="flex items-center gap-3 text-xs text-(--muted)" aria-hidden="true">
                <span className="h-px flex-1 bg-(--border)" />
                or use a password
                <span className="h-px flex-1 bg-(--border)" />
              </div>
            </>
          )}
          <Field label="Email">
            <input
              className={`${inputClass} w-full py-2`}
              type="email"
              autoComplete="username"
              ref={emailRef}
              required
              value={email}
              onChange={(e) => setEmail(e.target.value)}
            />
          </Field>
          <Field label="Password">
            <input
              className={`${inputClass} w-full py-2`}
              type="password"
              autoComplete="current-password"
              required
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
          </Field>
          {error && (
            <p role="alert" className="rounded-lg bg-(--error-bg) px-3 py-2 text-sm text-(--error-ink)">
              {error}
            </p>
          )}
          <Button type="submit" variant={sso ? "secondary" : "primary"} disabled={login.isPending} className="w-full py-2">
            {login.isPending ? "Signing in…" : "Sign in"}
          </Button>
        </form>
        <p className="mt-6 text-center text-xs text-(--muted)">
          No account? An admin can create one with <code className="rounded bg-(--surface-2) px-1 py-0.5">tokenkitty-server admin create-user</code>.
        </p>
      </div>
    </main>
  );
}
