import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { CircleAlert } from "lucide-react";
import { useState } from "react";
import { Link } from "react-router";
import { AddMoney, type Outcome, PaymentNotice } from "../components/add-money";
import { Facts, Section } from "../components/detail";
import { Button, Empty, ErrorNote, Mono, PageHeader, SkeletonRows } from "../components/ui";
import { type Balance, type BalanceTransaction, type Page, api } from "../lib/api";
import { exact, rupees, when, words } from "../lib/format";
import { useScope } from "../lib/session";

const head = "h-10 px-4 text-left text-[11px] font-semibold whitespace-nowrap text-muted";
const movements: Record<BalanceTransaction["type"], { label: string; adds: boolean }> = {
  top_up: { label: "Money added", adds: true },
  credit: { label: "Credit from Twixt", adds: true },
  charge: { label: "Charge", adds: false },
  refund: { label: "Refund", adds: false },
  refund_reversal: { label: "Refund returned", adds: true },
};

const cell = "h-12 px-4 whitespace-nowrap";

/** Why live sending stopped, and what to do about it. Unknown reasons get the last. */
const suspensions: Record<string, string> = {
  bounces: "Too many of this project's emails reached addresses that do not exist. Check addresses before you send to them.",
  complaints: "Too many recipients marked this project's emails as spam. Send only what a person expects because of something they just did.",
  unused_codes:
    "Almost none of the codes this project sent were entered. That usually means a sign-up form is being used to send codes to strangers: add a rate limit to it.",
  payment: "A payment into this wallet was disputed or taken back.",
  manual: "A person at Twixt stopped it.",
};

function Suspended({ reason }: { reason: string }) {
  return (
    <div role="alert" className="mb-6 flex items-start gap-3 rounded-card border border-border bg-surface p-4">
      <CircleAlert size={16} className="mt-0.5 shrink-0 text-fail" aria-hidden />
      <div>
        <p className="font-medium">Live sending is suspended</p>
        <p className="text-muted">
          {suspensions[reason] ?? suspensions.manual} Live messages are refused until Twixt resumes it, so write to us once this is fixed. Test mode
          still works, and the money in the wallet is untouched.
        </p>
      </div>
    </div>
  );
}

export function Wallet() {
  const { base, home, mode } = useScope();
  const [outcome, setOutcome] = useState<Outcome>();
  const balance = useQuery({
    queryKey: [base, "balance"],
    queryFn: () => api<Balance>("GET", `${base}/balance`),
    refetchInterval: 10_000,
  });
  const activity = useInfiniteQuery({
    queryKey: [base, "balance", "transactions"],
    queryFn: ({ pageParam }) =>
      api<Page<BalanceTransaction>>("GET", `${base}/balance/transactions?limit=25${pageParam ? `&starting_after=${pageParam}` : ""}`),
    initialPageParam: "",
    getNextPageParam: (last) => (last.has_more ? last.data.at(-1)?.id : undefined),
  });
  const rows = activity.data?.pages.flatMap((p) => p.data) ?? [];
  // Emails are charged in live mode only, so that is where their pages are.
  const liveHome = home.replace(/\/test$/, "/live");
  const b = balance.data;

  return (
    <>
      <PageHeader
        title="Wallet"
        description={
          mode === "test"
            ? "One prepaid balance for the whole project. Test mode never touches it: only live messages are charged."
            : "One prepaid balance for the whole project. A message is charged when it is handed over for delivery."
        }
        action={b?.live && <AddMoney onOutcome={setOutcome} />}
      />
      <PaymentNotice outcome={outcome} />
      {b?.suspension && <Suspended reason={b.suspension.reason} />}

      {balance.error ? (
        <div className="mb-6">
          <ErrorNote error={balance.error} onRetry={() => balance.refetch()} />
        </div>
      ) : (
        <Facts
          items={[
            { label: "Available", value: b ? rupees(b.available.amount) : "…" },
            { label: "Held for queued", value: b ? rupees(b.reserved.amount) : "…" },
            { label: "Spent today", value: b ? `${rupees(b.spent_today.amount)} of ${rupees(b.daily_spend_limit.amount)}` : "…" },
            { label: "Live sending", value: b ? (b.live ? "On" : "Suspended") : "…" },
          ]}
        />
      )}

      <Section title="Activity">
        {activity.error ? (
          <ErrorNote error={activity.error} onRetry={() => activity.refetch()} />
        ) : (
          <>
            {activity.isPending ? (
              <SkeletonRows rows={4} columns={["w-24", "w-16", "flex-1", "w-16"]} />
            ) : rows.length === 0 ? (
              <Empty title="No activity yet">Money added to the wallet and each message charged from it will be listed here.</Empty>
            ) : (
              <table className="w-full min-w-[560px] border-collapse md:min-w-0">
                <thead>
                  <tr className="border-b border-border">
                    <th className={head}>When</th>
                    <th className={head}>Type</th>
                    <th className={`${head} w-full`}>For</th>
                    <th className={`${head} text-right`}>Amount</th>
                  </tr>
                </thead>
                <tbody>
                  {rows.map((t) => (
                    <tr key={t.id} className="border-b border-border last:border-b-0">
                      <td className={`${cell} text-muted`} title={exact(t.created_at)}>
                        {when(t.created_at)}
                      </td>
                      <td className={cell}>{movements[t.type]?.label ?? words(t.type)}</td>
                      <td className={cell}>
                        {t.reference.startsWith("em_") ? (
                          <Link to={`${liveHome}/messages/emails/${t.reference}`} className="text-muted hover:text-accent">
                            <Mono>{t.reference}</Mono>
                          </Link>
                        ) : (
                          <Mono className="text-muted">{t.reference}</Mono>
                        )}
                      </td>
                      <td className={`${cell} text-right font-medium tabular-nums ${movements[t.type]?.adds ? "text-ok" : ""}`}>
                        {movements[t.type]?.adds ? "+" : "−"}
                        {rupees(t.amount.amount)}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </>
        )}
        {activity.hasNextPage && (
          <div className="flex justify-center border-t border-border py-2">
            <Button busy={activity.isFetchingNextPage} onClick={() => activity.fetchNextPage()}>
              Show more
            </Button>
          </div>
        )}
      </Section>
    </>
  );
}
