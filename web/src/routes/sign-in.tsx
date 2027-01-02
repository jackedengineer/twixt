import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Navigate, useSearchParams } from "react-router";
import { Button, ErrorNote } from "../components/ui";
import { type AuthProviders, type Session, api, apiUrl } from "../lib/api";
import { sessionKey, useSession } from "../lib/session";

const names = { google: "Google", github: "GitHub" } as const;

// Why a sign-in came back without a session. The server sends only a code.
const problems: Record<string, string> = {
  access_denied: "Sign-in was cancelled. Nothing was changed.",
  email_unverified: "That account has no verified email address. Verify it with the provider, then try again.",
  state_mismatch: "That sign-in link had expired or was opened in a different browser. Please start again.",
  exchange_failed: "The provider did not confirm the sign-in. Please try again.",
  sign_in_failed: "Something went wrong on our side. Please try again in a moment.",
};

const link =
  "inline-flex h-9 w-full items-center justify-center rounded-control border border-border-strong bg-surface px-3 font-medium transition-colors duration-100 hover:bg-sunken active:translate-y-px";

export function SignIn() {
  const client = useQueryClient();
  const [params] = useSearchParams();
  const { data: session } = useSession();
  const options = useQuery({ queryKey: ["auth-providers"], queryFn: () => api<AuthProviders>("GET", "/auth/providers"), staleTime: Infinity });
  const dev = useMutation({
    mutationFn: () => api<Session>("POST", "/session/dev", {}),
    onSuccess: (s) => client.setQueryData(sessionKey, s),
  });
  if (session) return <Navigate to="/" replace />;

  const code = params.get("error");
  const problem = code ? (problems[code] ?? problems.sign_in_failed) : null;
  const offered = options.data?.providers ?? [];
  const providers = (["google", "github"] as const).filter((p) => offered.includes(p));
  const closed = options.data && providers.length === 0 && !options.data.dev_sign_in;

  return (
    <main className="grid min-h-dvh place-items-center px-6">
      <title>Sign in · Twixt</title>
      <div className="w-full max-w-[340px]">
        <p className="mb-8 font-display text-[20px] leading-none font-semibold tracking-[-0.03em]">twixt</p>
        <h1 className="text-[20px] leading-7 font-semibold tracking-[-0.01em]">Sign in</h1>
        <p className="mt-1 mb-6 text-muted">Verification and email, with every message explained.</p>

        {problem && (
          <p role="alert" className="mb-4 rounded-card border border-border bg-surface p-3 text-fail">
            {problem}
          </p>
        )}
        {options.error && <ErrorNote error={options.error} onRetry={() => options.refetch()} />}
        {closed && (
          <p role="status" className="rounded-card border border-border bg-surface p-4 text-muted">
            Sign-in is not open on this server yet.
          </p>
        )}

        <div className="grid gap-2">
          {providers.map((p) => (
            // A full navigation, not a fetch: the browser has to leave for the provider.
            <a key={p} href={apiUrl(`/auth/${p}/start`)} className={link}>
              Continue with {names[p]}
            </a>
          ))}
        </div>
        {providers.length > 0 && (
          <p className="mt-3 text-[12px] text-muted">New here? Signing in creates your account and a first project. Twixt only reads your name and email address.</p>
        )}

        {options.data?.dev_sign_in && (
          <div className={providers.length > 0 ? "mt-6 border-t border-border pt-6" : ""}>
            <Button variant={providers.length > 0 ? "secondary" : "primary"} className="w-full" busy={dev.isPending} onClick={() => dev.mutate()}>
              Continue as dev@twixt.test
            </Button>
            <p className="mt-3 text-[12px] text-muted">Development sign-in. It needs no password and exists only on a local server.</p>
            {dev.error && (
              <div className="mt-4">
                <ErrorNote error={dev.error} />
              </div>
            )}
          </div>
        )}
      </div>
    </main>
  );
}
