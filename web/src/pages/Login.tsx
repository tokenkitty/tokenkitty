import { useMutation, useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useState } from "react";
import { api, ApiError, type Me } from "../lib/api";
import { inputClass } from "../components/ui";

export default function Login() {
  const client = useQueryClient();
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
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
    <main className="flex min-h-screen items-center justify-center p-4">
      <form onSubmit={submit} className="w-full max-w-sm space-y-4 rounded-lg border border-(--border) bg-(--surface) p-6">
        <div className="flex items-center gap-3">
          <img src="/favicon.svg" alt="" width={36} height={36} />
          <h1 className="text-xl font-semibold">Sign in to Tokenkitty</h1>
        </div>
        <label className="block space-y-1 text-sm">
          <span className="text-(--ink-2)">Email</span>
          <input
            className={`${inputClass} w-full`}
            type="email"
            autoComplete="username"
            required
            value={email}
            onChange={(e) => setEmail(e.target.value)}
          />
        </label>
        <label className="block space-y-1 text-sm">
          <span className="text-(--ink-2)">Password</span>
          <input
            className={`${inputClass} w-full`}
            type="password"
            autoComplete="current-password"
            required
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
        </label>
        {error && (
          <p role="alert" className="text-sm text-(--error-ink)">
            {error}
          </p>
        )}
        <button
          type="submit"
          disabled={login.isPending}
          className="w-full rounded-md bg-(--accent) px-3 py-2 text-sm font-medium text-(--accent-ink) hover:opacity-90 disabled:opacity-60"
        >
          {login.isPending ? "Signing in…" : "Sign in"}
        </button>
        <p className="text-xs text-(--muted)">
          No account? An admin can create one with <code>tokenkitty-server admin create-user</code>.
        </p>
      </form>
    </main>
  );
}
