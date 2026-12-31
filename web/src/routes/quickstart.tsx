import { useMutation, useQuery } from "@tanstack/react-query";
import { Check } from "lucide-react";
import type { ReactNode } from "react";
import { Link } from "react-router";
import { Button, Card, CopyButton, ErrorNote, PageHeader } from "../components/ui";
import { type ApiKey, type Balance, type Page, type Verification, api } from "../lib/api";
import { useScope } from "../lib/session";

const API_URL = import.meta.env.VITE_PUBLIC_API_URL ?? "http://localhost:8080";

export function Quickstart() {
  const { base, home, mode } = useScope();

  // A key made here is kept in memory only, to fill in the snippets below.
  // It is gone on reload, like any key after it is first shown.
  const key = useMutation({ mutationFn: () => api<ApiKey>("POST", `${base}/api_keys`, { name: "Quickstart" }) });
  const secret = key.data?.secret;

  // Watch for the first request to arrive, so the steps tick themselves.
  const recent = useQuery({
    queryKey: [base, "quickstart"],
    queryFn: () => api<Page<Verification>>("GET", `${base}/verifications?limit=20`),
    refetchInterval: (q) => (q.state.data?.data.some((v) => v.status === "verified") ? false : 2500),
  });
  // Until the first answer is in, nothing is known about this project: say
  // so, and do not offer a key to someone who may already have one.
  const loading = recent.isPending;
  const latest = recent.data?.data[0];
  const sent = Boolean(latest);
  const verified = recent.data?.data.some((v) => v.status === "verified") ?? false;

  // A live code is only sent when the wallet can pay for it, so say so before
  // the first request is refused rather than after.
  const live = mode === "live";
  const balance = useQuery({
    queryKey: [base, "balance"],
    queryFn: () => api<Balance>("GET", `${base}/balance`),
    enabled: live,
    refetchInterval: 10_000,
  });
  const waiting = loading || (live && balance.isPending);
  const suspended = live && balance.data?.live === false;
  const empty = live && balance.data !== undefined && Number(balance.data.available.amount) <= 0;

  const auth = `-H "Authorization: Bearer ${secret ?? `sk_${mode}_...`}"`;
  const to = live ? `{"email": "you@example.com"}` : `{"phone_number": "+919876543210"}`;
  const code = live ? "CODE_FROM_THE_EMAIL" : "123456";
  const send = `curl ${API_URL}/v1/verifications \\\n  ${auth} \\\n  -d '{"to": ${to}}'`;
  const check = `curl ${API_URL}/v1/verifications/${latest?.id ?? "ver_..."}/check \\\n  ${auth} \\\n  -d '{"code": "${code}"}'`;

  return (
    <>
      <PageHeader
        title="Quickstart"
        description={
          live
            ? "Send a real verification code by email and check it. Each code is charged to your wallet. SMS and WhatsApp are not available in live mode yet."
            : "Send a verification code and check it. In test mode nothing is sent and the code is always 123456."
        }
      />
      <ol className="space-y-4">
        <Step n={1} done={Boolean(secret) || sent} title={`Get a ${mode} key`}>
          {loading && !secret ? (
            <div aria-hidden>
              <Placeholder className="mb-3 w-80" />
              <div className="h-8 w-36 rounded-control bg-sunken" />
            </div>
          ) : sent && !secret ? (
            <p className="text-muted">
              You already have a working key, but it cannot be shown again. Use the copy you saved, or create another in <Link className="text-accent underline-offset-2 hover:underline" to={`${home}/api-keys`}>API keys</Link>.
            </p>
          ) : secret ? (
            <p className="text-muted">Created. It is filled into the commands below for now; copy it somewhere safe, because it is not shown again.</p>
          ) : (
            <>
              <p className="mb-3 text-muted">
                Create one here to fill it into the commands below, or use a key you already have from <Link className="text-accent underline-offset-2 hover:underline" to={`${home}/api-keys`}>API keys</Link>.
              </p>
              <Button variant="primary" busy={key.isPending} onClick={() => key.mutate()}>
                Create a {mode} key
              </Button>
              {key.error && (
                <div className="mt-3">
                  <ErrorNote error={key.error} />
                </div>
              )}
            </>
          )}
        </Step>
        <Step n={2} done={sent} title={live ? "Send a code to your own email" : "Send a code"}>
          <Snippet code={send} />
          {(!secret || live) && (
            <p className="mt-2 text-muted">
              Before you run it, put{" "}
              {!secret && (
                <>
                  your key in place of <Code>{`sk_${mode}_...`}</Code>
                </>
              )}
              {!secret && live && " and "}
              {live && (
                <>
                  your own address in place of <Code>you@example.com</Code>
                </>
              )}
              .
            </p>
          )}
          {waiting ? (
            <Placeholder className="mt-2 w-56" />
          ) : suspended || empty ? (
            <p className="mt-2 text-muted">
              {suspended ? "Live sending is suspended, so this will be refused. " : "Your wallet is empty, so this will be refused. "}
              <Link className="text-accent underline-offset-2 hover:underline" to={`${home}/wallet`}>
                {suspended ? "See why in Wallet" : "Open Wallet"}
              </Link>
              .
            </p>
          ) : (
            <p className="mt-2 text-muted">{sent ? "Received. It is in Messages with its full timeline." : "Waiting for your first request…"}</p>
          )}
        </Step>
        <Step n={3} done={verified} title="Check the code">
          <Snippet code={check} />
          <p className="mt-2 text-muted">
            {verified ? (
              <>
                Verified. <Link className="text-accent underline-offset-2 hover:underline" to={`${home}/messages`}>See what happened, step by step</Link>.
              </>
            ) : (
              "The response says valid: true when the code matches."
            )}
          </p>
        </Step>
      </ol>
      {live && (
        <p className="mt-4 text-muted">
          Sending your own emails, such as receipts?{" "}
          <Link className="text-accent underline-offset-2 hover:underline" to={`${home}/domains`}>
            Verify your domain
          </Link>{" "}
          first. Codes do not need one.
        </p>
      )}
    </>
  );
}

function Step({ n, done, title, children }: { n: number; done: boolean; title: string; children: ReactNode }) {
  return (
    <li>
      <Card className="grid grid-cols-[24px_1fr] gap-x-3 p-4">
        <span
          aria-hidden
          className={`mt-px flex size-6 items-center justify-center rounded-full border text-[12px] font-medium ${done ? "border-transparent bg-accent text-on-accent" : "border-border-strong text-muted"}`}
        >
          {done ? <Check size={14} /> : n}
        </span>
        <div className="min-w-0">
          <h2 className="mb-2 text-[14px] leading-6 font-semibold">
            {title}
            {done && <span className="sr-only"> (done)</span>}
          </h2>
          {children}
        </div>
      </Card>
    </li>
  );
}

/** A value to type or replace, set apart from the sentence around it. */
function Code({ children }: { children: ReactNode }) {
  return <code className="rounded-[4px] bg-sunken px-1 py-px font-mono text-[12px] text-text">{children}</code>;
}

/** Stands in for one line of text that is not known yet. */
function Placeholder({ className }: { className: string }) {
  return (
    <div aria-hidden className={`flex h-[1.5em] max-w-full items-center ${className}`}>
      <div className="h-2.5 w-full rounded-full bg-sunken" />
    </div>
  );
}

function Snippet({ code }: { code: string }) {
  return (
    <div className="relative rounded-control border border-border bg-sunken">
      <div className="absolute top-1.5 right-1.5">
        <CopyButton value={code} label="Copy command" />
      </div>
      <pre className="overflow-auto p-3 pr-10 font-mono text-[12px] leading-5">{code}</pre>
    </div>
  );
}
