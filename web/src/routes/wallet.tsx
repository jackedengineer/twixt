import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { Link } from "react-router";
import { Facts, Section } from "../components/detail";
import { Button, Empty, ErrorNote, Mono, PageHeader, SkeletonRows } from "../components/ui";
import { type Balance, type BalanceTransaction, type Page, api } from "../lib/api";
import { exact, rupees, when } from "../lib/format";
import { useScope } from "../lib/session";

const head = "h-9 px-4 text-left text-[12px] font-medium whitespace-nowrap text-muted";
const cell = "h-9 px-4 whitespace-nowrap";

export function Wallet() {
  const { base, home, mode } = useScope();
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
      />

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
            { label: "Live sending", value: b ? (b.live ? "Approved" : "Not approved yet") : "…" },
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
                      <td className={cell}>{t.type === "top_up" ? "Money added" : "Charge"}</td>
                      <td className={cell}>
                        {t.reference.startsWith("em_") ? (
                          <Link to={`${liveHome}/messages/emails/${t.reference}`} className="text-muted hover:text-accent">
                            <Mono>{t.reference}</Mono>
                          </Link>
                        ) : (
                          <Mono className="text-muted">{t.reference}</Mono>
                        )}
                      </td>
                      <td className={`${cell} text-right font-medium tabular-nums ${t.type === "top_up" ? "text-ok" : ""}`}>
                        {t.type === "top_up" ? "+" : "−"}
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
