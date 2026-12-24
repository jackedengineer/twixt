import { useInfiniteQuery } from "@tanstack/react-query";
import { Link, useNavigate, useSearchParams } from "react-router";
import { Button, Card, Empty, ErrorNote, Mono, PageHeader, SkeletonRows, Status } from "../components/ui";
import { type Email, type Page, type Verification, api } from "../lib/api";
import { exact, rupees, when, words } from "../lib/format";
import { useScope } from "../lib/session";

const kinds = {
  verifications: { label: "Verifications", statuses: ["pending", "verified", "failed", "expired", "canceled", "blocked"] },
  emails: { label: "Emails", statuses: ["queued", "sent", "delivered", "bounced", "complained"] },
} as const;
type Kind = keyof typeof kinds;

const head = "h-9 px-4 text-left text-[12px] font-medium whitespace-nowrap text-muted";
const cell = "h-9 px-4 whitespace-nowrap";

export function Messages() {
  const { base, home, mode } = useScope();
  const navigate = useNavigate();
  // Filters live in the URL, so a view can be bookmarked or shared.
  const [params, setParams] = useSearchParams();
  const kind: Kind = params.get("kind") === "emails" ? "emails" : "verifications";
  const status = (kinds[kind].statuses as readonly string[]).includes(params.get("status") ?? "") ? params.get("status")! : "";

  const list = useInfiniteQuery({
    queryKey: [base, kind, status],
    initialPageParam: "",
    queryFn: ({ pageParam }) => {
      const q = new URLSearchParams({ limit: "30" });
      if (status) q.set("status", status);
      if (pageParam) q.set("starting_after", pageParam);
      return api<Page<Verification | Email>>("GET", `${base}/${kind}?${q}`);
    },
    getNextPageParam: (last) => (last.has_more ? last.data.at(-1)?.id : undefined),
  });
  const rows = list.data?.pages.flatMap((p) => p.data) ?? [];
  const open = (id: string) => `${home}/messages/${kind}/${id}`;

  return (
    <>
      <PageHeader title="Messages" description="Every verification and email, newest first. Open one to see what happened to it, step by step." />
      <div className="mb-3 flex items-center gap-3">
        <div role="group" aria-label="Kind of message" className="flex gap-0.5 rounded-control border border-border bg-sunken p-0.5">
          {(Object.keys(kinds) as Kind[]).map((k) => (
            <button
              key={k}
              type="button"
              aria-pressed={kind === k}
              onClick={() => setParams(k === "verifications" ? {} : { kind: k })}
              className={`h-7 rounded-[4px] px-3 font-medium ${kind === k ? "bg-surface text-text shadow-[inset_0_0_0_1px_var(--border)]" : "text-muted hover:text-text"}`}
            >
              {kinds[k].label}
            </button>
          ))}
        </div>
        <label className="sr-only" htmlFor="status">
          Status
        </label>
        <select
          id="status"
          value={status}
          onChange={(e) => {
            const next = new URLSearchParams(params);
            if (e.target.value) next.set("status", e.target.value);
            else next.delete("status");
            setParams(next);
          }}
          className="h-8 rounded-control border border-border-strong bg-surface px-2"
        >
          <option value="">Any status</option>
          {kinds[kind].statuses.map((s) => (
            <option key={s} value={s}>
              {words(s)}
            </option>
          ))}
        </select>
      </div>

      {list.error ? (
        <ErrorNote error={list.error} onRetry={() => list.refetch()} />
      ) : (
        <Card className="overflow-hidden">
          <table className="w-full border-collapse">
            <thead>
              <tr className="border-b border-border">
                <th className={head}>Status</th>
                <th className={head}>{kind === "emails" ? "To" : "Recipient"}</th>
                <th className={`${head} w-full`}>{kind === "emails" ? "Subject" : "Channel"}</th>
                {kind === "verifications" && <th className={`${head} text-right`}>Cost</th>}
                <th className={head}>ID</th>
                <th className={`${head} text-right`}>Created</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((m) => (
                <tr
                  key={m.id}
                  onClick={() => navigate(open(m.id))}
                  className="cursor-pointer border-b border-border last:border-b-0 hover:bg-sunken"
                >
                  <td className={cell}>
                    <Status value={m.status} />
                  </td>
                  {m.object === "verification" ? (
                    <>
                      <td className={cell}>
                        <Mono>{m.to.phone_number ?? m.to.email}</Mono>
                      </td>
                      <td className={`${cell} text-muted`}>{m.verified_channel ?? m.attempts.at(-1)?.channel ?? m.channels.join(", ")}</td>
                      <td className={`${cell} text-right`}>{rupees(m.cost.amount)}</td>
                    </>
                  ) : (
                    <>
                      <td className={cell}>
                        <Mono>{m.to[0]}</Mono>
                        {m.to.length + m.cc.length + m.bcc.length > 1 && <span className="text-muted"> +{m.to.length + m.cc.length + m.bcc.length - 1}</span>}
                      </td>
                      <td className={`${cell} max-w-0 truncate`}>{m.subject}</td>
                    </>
                  )}
                  <td className={cell}>
                    {/* The link makes the row reachable by keyboard. */}
                    <Link to={open(m.id)} onClick={(e) => e.stopPropagation()} className="text-muted hover:text-accent">
                      <Mono>{m.id}</Mono>
                    </Link>
                  </td>
                  <td className={`${cell} text-right text-muted`} title={exact(m.created_at)}>
                    {when(m.created_at)}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {list.isPending && <SkeletonRows columns={["w-20", "w-32", "flex-1", "w-40", "w-16"]} />}
          {!list.isPending && rows.length === 0 && (
            <Empty title={status ? `No ${status} ${kind} yet` : `No ${kind} yet`}>
              {status ? (
                "Try another status."
              ) : (
                <>
                  Send one with a {mode} key and it appears here. <Link className="text-accent underline-offset-2 hover:underline" to={`${home}/quickstart`}>Open the quickstart</Link>.
                </>
              )}
            </Empty>
          )}
        </Card>
      )}
      {list.hasNextPage && (
        <div className="mt-3 text-center">
          <Button busy={list.isFetchingNextPage} onClick={() => list.fetchNextPage()}>
            Load more
          </Button>
        </div>
      )}
    </>
  );
}
