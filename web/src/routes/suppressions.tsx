import { useInfiniteQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import { type FormEvent, useState } from "react";
import { Link } from "react-router";
import { Button, Card, Dialog, Empty, ErrorNote, Mono, PageHeader, SkeletonRows } from "../components/ui";
import { type Page, type Suppression, api } from "../lib/api";
import { exact, when } from "../lib/format";
import { useScope } from "../lib/session";

const head = "h-10 px-4 text-left text-[11px] font-semibold whitespace-nowrap text-muted";
const cell = "h-12 px-4 whitespace-nowrap";
const input = "h-9 w-full rounded-control border border-border-strong bg-surface px-2.5 font-mono text-[12px] placeholder:text-muted";

const reasons: Record<string, string> = {
  hard_bounce: "Bounced permanently",
  complaint: "Marked as spam",
  manual: "Added by hand",
};

export function Suppressions() {
  const { base, home } = useScope();
  const client = useQueryClient();
  const [filter, setFilter] = useState("");
  const [typed, setTyped] = useState("");
  const list = useInfiniteQuery({
    queryKey: [base, "suppressions", filter],
    queryFn: ({ pageParam }) => {
      const query = new URLSearchParams({ limit: "25" });
      if (filter) query.set("email", filter);
      if (pageParam) query.set("starting_after", pageParam);
      return api<Page<Suppression>>("GET", `${base}/suppressions?${query}`);
    },
    initialPageParam: "",
    getNextPageParam: (last) => (last.has_more ? last.data.at(-1)?.id : undefined),
  });
  const rows = list.data?.pages.flatMap((p) => p.data) ?? [];
  const refresh = () => client.invalidateQueries({ queryKey: [base, "suppressions"] });

  const [adding, setAdding] = useState(false);
  const [address, setAddress] = useState("");
  const [removing, setRemoving] = useState<Suppression | null>(null);
  const closeAdd = () => {
    setAdding(false);
    setAddress("");
    add.reset();
  };
  const add = useMutation({
    mutationFn: (email: string) => api<Suppression>("POST", `${base}/suppressions`, { email }),
    onSuccess: () => {
      closeAdd();
      return refresh();
    },
  });
  const remove = useMutation({
    mutationFn: (s: Suppression) => api("DELETE", `${base}/suppressions/${s.id}`),
    onSuccess: () => {
      setRemoving(null);
      return refresh();
    },
  });

  return (
    <>
      <PageHeader
        title="Suppressions"
        description="Addresses Twixt will not send email to. One is added when it bounces permanently or its owner marks an email as spam."
        action={
          <Button variant="primary" onClick={() => setAdding(true)}>
            <Plus size={14} aria-hidden /> Add address
          </Button>
        }
      />

      <form
        className="mb-4 flex max-w-md gap-2"
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          setFilter(typed.trim());
        }}
      >
        <input
          aria-label="Find an address"
          type="search"
          autoCapitalize="none"
          spellCheck={false}
          value={typed}
          onChange={(e) => {
            setTyped(e.target.value);
            if (e.target.value === "") setFilter("");
          }}
          placeholder="Find an exact address"
          className={input}
        />
        <Button type="submit">Find</Button>
      </form>

      {list.error ? (
        <ErrorNote error={list.error} onRetry={() => list.refetch()} />
      ) : (
        <Card>
          {list.isPending ? (
            <SkeletonRows rows={3} columns={["flex-1", "w-28", "w-20", "w-14"]} />
          ) : rows.length === 0 ? (
            filter ? (
              <Empty title="Not suppressed">
                <Mono>{filter}</Mono> is not on the list in this mode. Email to it will be sent.
              </Empty>
            ) : (
              <Empty title="No suppressed addresses">Addresses that bounce permanently or complain will be listed here.</Empty>
            )
          ) : (
            <table className="w-full min-w-[560px] border-collapse md:min-w-0">
              <thead>
                <tr className="border-b border-border">
                  <th className={`${head} w-full`}>Address</th>
                  <th className={head}>Why</th>
                  <th className={head}>Caused by</th>
                  <th className={head}>Added</th>
                  <th className={head} />
                </tr>
              </thead>
              <tbody>
                {rows.map((s) => (
                  <tr key={s.id} className="border-b border-border last:border-b-0">
                    <td className={cell}>
                      <Mono>{s.email}</Mono>
                    </td>
                    <td className={cell}>{reasons[s.reason] ?? s.reason}</td>
                    <td className={cell}>
                      {s.email_id ? (
                        <Link to={`${home}/messages/emails/${s.email_id}`} className="text-muted hover:text-accent">
                          <Mono>{s.email_id}</Mono>
                        </Link>
                      ) : s.verification_id ? (
                        <Link to={`${home}/messages/verifications/${s.verification_id}`} className="text-muted hover:text-accent">
                          <Mono>{s.verification_id}</Mono>
                        </Link>
                      ) : (
                        <span className="text-muted">—</span>
                      )}
                    </td>
                    <td className={`${cell} text-muted`} title={exact(s.created_at)}>
                      {when(s.created_at)}
                    </td>
                    <td className={`${cell} text-right`}>
                      <Button variant="ghost" className="h-7 px-2" onClick={() => setRemoving(s)}>
                        Remove
                      </Button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
          {list.hasNextPage && (
            <div className="flex justify-center border-t border-border py-2">
              <Button busy={list.isFetchingNextPage} onClick={() => list.fetchNextPage()}>
                Show more
              </Button>
            </div>
          )}
        </Card>
      )}

      <Dialog open={adding} onClose={closeAdd} title="Suppress an address">
        <form
          onSubmit={(e: FormEvent) => {
            e.preventDefault();
            add.mutate(address.trim());
          }}
        >
          <label htmlFor="suppress-email" className="mb-1 block font-medium">
            Email address
          </label>
          <input
            id="suppress-email"
            type="email"
            autoFocus
            required
            autoCapitalize="none"
            spellCheck={false}
            value={address}
            onChange={(e) => setAddress(e.target.value)}
            placeholder="asha@example.com"
            className={input}
          />
          <p className="mt-1 text-[12px] text-muted">Use this when someone asks not to be emailed. Any email that includes the address will be refused.</p>
          {add.error && (
            <div className="mt-3">
              <ErrorNote error={add.error} />
            </div>
          )}
          <div className="mt-5 flex justify-end gap-2">
            <Button onClick={closeAdd}>Cancel</Button>
            <Button type="submit" variant="primary" busy={add.isPending} disabled={!address.trim()}>
              Suppress address
            </Button>
          </div>
        </form>
      </Dialog>

      <Dialog open={removing !== null} onClose={() => setRemoving(null)} title="Send to this address again?">
        <p className="text-muted">
          Email to <Mono className="break-all text-text">{removing?.email}</Mono> will be sent again.
          {removing?.reason === "complaint" && " Its owner marked an email as spam; emailing them again can harm your delivery to everyone else."}
          {removing?.reason === "hard_bounce" && " It bounced permanently, so remove it only if the mailbox now exists. Another bounce puts it back."}
        </p>
        {remove.error && (
          <div className="mt-3">
            <ErrorNote error={remove.error} />
          </div>
        )}
        <div className="mt-5 flex justify-end gap-2">
          <Button onClick={() => setRemoving(null)}>Keep suppressed</Button>
          <Button variant="danger" busy={remove.isPending} onClick={() => removing && remove.mutate(removing)}>
            Remove
          </Button>
        </div>
      </Dialog>
    </>
  );
}
