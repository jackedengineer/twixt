import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Navigate } from "react-router";
import { Button, ErrorNote } from "../components/ui";
import { ApiError, api, type Session } from "../lib/api";
import { sessionKey, useSession } from "../lib/session";

export function SignIn() {
  const client = useQueryClient();
  const { data: session } = useSession();
  const signIn = useMutation({
    mutationFn: () => api<Session>("POST", "/session/dev", {}),
    onSuccess: (s) => client.setQueryData(sessionKey, s),
  });
  if (session) return <Navigate to="/" replace />;

  // The development route does not exist on a production server.
  const unavailable = signIn.error instanceof ApiError && (signIn.error.status === 404 || signIn.error.status === 405);

  return (
    <main className="grid min-h-dvh place-items-center px-6">
      <div className="w-full max-w-[340px]">
        <p className="mb-8 text-[15px] font-semibold tracking-[-0.01em]">Twixt</p>
        <h1 className="text-[20px] leading-7 font-semibold tracking-[-0.01em]">Sign in</h1>
        <p className="mt-1 mb-6 text-muted">Verification and email, with every message explained.</p>
        {unavailable ? (
          <p role="status" className="rounded-card border border-border bg-surface p-4 text-muted">
            Sign-in is not open yet. This server only allows it in local development.
          </p>
        ) : (
          <>
            <Button variant="primary" className="w-full" busy={signIn.isPending} onClick={() => signIn.mutate()}>
              Continue as dev@twixt.test
            </Button>
            <p className="mt-3 text-[12px] text-muted">Development sign-in. It needs no password and exists only on a local server.</p>
            {signIn.error && !unavailable && (
              <div className="mt-4">
                <ErrorNote error={signIn.error} />
              </div>
            )}
          </>
        )}
      </div>
    </main>
  );
}
