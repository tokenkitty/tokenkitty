import { useMutation, useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useState } from "react";
import { api, ApiError, type Me } from "../lib/api";
import { MoonIcon, SunIcon } from "../components/icons";
import { Button, Field, inputClass } from "../components/ui";
import { useTheme } from "../lib/theme";

export default function Login() {
  const client = useQueryClient();
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const { dark, setTheme } = useTheme();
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
          <Field label="Email">
            <input
              className={`${inputClass} w-full py-2`}
              type="email"
              autoComplete="username"
              autoFocus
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
          <Button type="submit" variant="primary" disabled={login.isPending} className="w-full py-2">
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
