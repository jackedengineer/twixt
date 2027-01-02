import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import { type FormEvent, useState } from "react";
import { Link } from "react-router";
import { Section } from "../components/detail";
import { Button, Card, CopyButton, Dialog, Empty, ErrorNote, Mono, PageHeader, SkeletonRows, Status } from "../components/ui";
import { type Page, type TwixtEvent, type WebhookEndpoint, api, eventTypes } from "../lib/api";
import { exact, when, words } from "../lib/format";
import { useScope } from "../lib/session";

const head = "h-10 px-4 text-left text-[11px] font-semibold whitespace-nowrap text-muted";
const cell = "h-12 px-4 whitespace-nowrap";

/** The host of a URL, which is enough to tell endpoints apart in a row. */
function hostOf(url: string | undefined): string | undefined {
  try {
    return url ? new URL(url).host : undefined;
  } catch {
    return url;
  }
}

export function Webhooks() {
  const { base, home, mode } = useScope();
  const client = useQueryClient();
  const queryKey = [base, "webhook-endpoints"];
  const endpoints = useQuery({ queryKey, queryFn: () => api<Page<WebhookEndpoint>>("GET", `${base}/webhook_endpoints`) });
  // Recent events show whether deliveries are getting through.
  const events = useQuery({
    queryKey: [base, "recent-events"],
    queryFn: () => api<Page<TwixtEvent>>("GET", `${base}/events?limit=25`),
    refetchInterval: 5000,
  });

  const [creating, setCreating] = useState(false);
  const [url, setUrl] = useState("");
  const [everything, setEverything] = useState(true);
  const [chosen, setChosen] = useState<string[]>([]);
  const [deleting, setDeleting] = useState<WebhookEndpoint | null>(null);

  const create = useMutation({
    mutationFn: () => api<WebhookEndpoint>("POST", `${base}/webhook_endpoints`, { url, events: everything ? ["*"] : chosen }),
    onSuccess: () => client.invalidateQueries({ queryKey }),
  });
  const remove = useMutation({
    mutationFn: (e: WebhookEndpoint) => api("DELETE", `${base}/webhook_endpoints/${e.id}`),
    onSuccess: () => {
      setDeleting(null);
      return client.invalidateQueries({ queryKey });
    },
  });

  const closeCreate = () => {
    setCreating(false);
    setUrl("");
    setEverything(true);
    setChosen([]);
    create.reset(); // forget the secret
  };
  const toggle = (t: string) => setChosen((c) => (c.includes(t) ? c.filter((x) => x !== t) : [...c, t]));
  const deliveries = (events.data?.data ?? []).flatMap((e) => e.deliveries.map((d) => ({ e, d })));
  const urlOf = new Map(endpoints.data?.data.map((e) => [e.id, e.url]));

  return (
    <>
      <PageHeader
        title="Webhooks"
        description={`Twixt sends a signed request to your server when something happens in ${mode} mode. Failed deliveries are retried for about three days.`}
        action={
          <Button variant="primary" onClick={() => setCreating(true)}>
            <Plus size={14} aria-hidden /> Add endpoint
          </Button>
        }
      />

      {endpoints.error ? (
        <ErrorNote error={endpoints.error} onRetry={() => endpoints.refetch()} />
      ) : (
        <Card className="mb-6">
          <table className="w-full min-w-[560px] border-collapse md:min-w-0">
            <thead>
              <tr className="border-b border-border">
                <th className={`${head} w-full`}>URL</th>
                <th className={head}>Events</th>
                <th className={head}>Status</th>
                <th className={head}>Added</th>
                <th className={head}>
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {endpoints.data?.data.map((e) => (
                <tr key={e.id} className="border-b border-border last:border-b-0">
                  <td className={`${cell} max-w-0 truncate`} title={e.url}>
                    <Mono>{e.url}</Mono>
                  </td>
                  <td className={`${cell} text-muted`} title={e.events.join(", ")}>
                    {e.events.includes("*") ? "All events" : e.events.length === 1 ? e.events[0] : `${e.events.length} event types`}
                  </td>
                  <td className={cell} title={e.disabled_reason ? words(e.disabled_reason) : undefined}>
                    <Status value={e.status} />
                  </td>
                  <td className={`${cell} text-muted`} title={exact(e.created_at)}>
                    {when(e.created_at)}
                  </td>
                  <td className={`${cell} text-right`}>
                    <Button variant="ghost" className="h-7 px-2" onClick={() => setDeleting(e)}>
                      Delete
                    </Button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {endpoints.isPending && <SkeletonRows rows={2} columns={["flex-1", "w-24", "w-16", "w-16"]} />}
          {endpoints.data?.data.length === 0 && (
            <Empty title="No endpoints yet">Add the URL on your server that should hear about verified codes, bounced emails and the rest.</Empty>
          )}
        </Card>
      )}

      <Section title="Recent deliveries">
        {events.error ? (
          <div className="p-4">
            <ErrorNote error={events.error} onRetry={() => events.refetch()} />
          </div>
        ) : deliveries.length === 0 ? (
          <p className="px-4 py-3 text-muted">{events.isPending ? "Loading…" : "Nothing has been delivered yet. Deliveries appear here as events happen."}</p>
        ) : (
          <table className="w-full min-w-[560px] border-collapse md:min-w-0">
            <tbody>
              {deliveries.map(({ e, d }) => {
                const kind = e.data.object === "email" ? "emails" : e.data.object === "verification" ? "verifications" : null;
                return (
                  <tr key={d.id} className="border-b border-border last:border-b-0">
                    <td className={cell}>
                      <Status value={d.status} />
                    </td>
                    <td className={cell}>
                      <Mono>{e.type}</Mono>
                    </td>
                    <td className={`${cell} w-full text-muted`}>
                      {d.attempts} {d.attempts === 1 ? "attempt" : "attempts"}
                      {d.last_response_status && `, HTTP ${d.last_response_status}`}
                      {d.last_error && !d.last_error.startsWith("http_") && `, ${words(d.last_error).toLowerCase()}`}
                      {d.next_attempt_at && `, next try ${when(d.next_attempt_at)}`}
                    </td>
                    <td className={`${cell} max-w-[220px] truncate text-muted`} title={urlOf.get(d.endpoint_id)}>
                      {hostOf(urlOf.get(d.endpoint_id)) ?? "Deleted endpoint"}
                    </td>
                    <td className={cell}>
                      {e.data.id && kind ? (
                        <Link to={`${home}/messages/${kind}/${e.data.id}`} className="text-muted hover:text-accent">
                          <Mono>{e.data.id}</Mono>
                        </Link>
                      ) : (
                        e.data.id && <Mono className="text-muted">{e.data.id}</Mono>
                      )}
                    </td>
                    <td className={`${cell} text-right text-muted`} title={exact(e.created_at)}>
                      {when(e.created_at)}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        )}
      </Section>

      <Dialog open={creating} onClose={closeCreate} title={create.data ? "Copy your signing secret now" : "Add an endpoint"}>
        {create.data?.secret ? (
          <>
            <p className="mb-3 text-muted">
              Use this secret to check that a request really came from Twixt. It is shown only once. Deliveries follow the Standard Webhooks format, so its libraries can verify them.
            </p>
            <div className="flex items-center gap-2 rounded-control border border-border bg-sunken py-1.5 pr-1.5 pl-3">
              <Mono className="min-w-0 flex-1 break-all">{create.data.secret}</Mono>
              <CopyButton value={create.data.secret} label="Copy secret" />
            </div>
            <div className="mt-5 flex justify-end">
              <Button variant="primary" onClick={closeCreate}>
                Done
              </Button>
            </div>
          </>
        ) : (
          <form
            onSubmit={(e: FormEvent) => {
              e.preventDefault();
              create.mutate();
            }}
          >
            <label htmlFor="endpoint-url" className="mb-1 block font-medium">
              Endpoint URL
            </label>
            <input
              id="endpoint-url"
              type="url"
              autoFocus
              required
              maxLength={2048}
              value={url}
              onChange={(e) => setUrl(e.target.value)}
              placeholder="https://example.com/webhooks/twixt"
              className="h-9 w-full rounded-control border border-border-strong bg-surface px-2.5 font-mono text-[12px] placeholder:text-muted"
            />
            <p className="mt-1 text-[12px] text-muted">Must be HTTPS and reachable from the internet.</p>

            <fieldset className="mt-4">
              <legend className="mb-1 font-medium">Events</legend>
              <label className="flex h-7 items-center gap-2">
                <input type="radio" name="scope" checked={everything} onChange={() => setEverything(true)} className="accent-accent" />
                All events, including types added later
              </label>
              <label className="flex h-7 items-center gap-2">
                <input type="radio" name="scope" checked={!everything} onChange={() => setEverything(false)} className="accent-accent" />
                Only the ones I choose
              </label>
              {!everything && (
                <div className="mt-2 grid grid-cols-2 gap-x-4 rounded-control border border-border p-3">
                  {Object.entries(eventTypes).map(([group, types]) => (
                    <div key={group}>
                      <p className="mb-1 text-[12px] text-muted">{group}</p>
                      {types.map((t) => (
                        <label key={t} className="flex h-6 items-center gap-2">
                          <input type="checkbox" checked={chosen.includes(t)} onChange={() => toggle(t)} className="accent-accent" />
                          {words(t.split(".")[1] ?? t)}
                        </label>
                      ))}
                    </div>
                  ))}
                </div>
              )}
            </fieldset>

            {create.error && (
              <div className="mt-3">
                <ErrorNote error={create.error} />
              </div>
            )}
            <div className="mt-5 flex justify-end gap-2">
              <Button onClick={closeCreate}>Cancel</Button>
              <Button type="submit" variant="primary" busy={create.isPending} disabled={!url.trim() || (!everything && chosen.length === 0)}>
                Add endpoint
              </Button>
            </div>
          </form>
        )}
      </Dialog>

      <Dialog open={deleting !== null} onClose={() => setDeleting(null)} title="Delete this endpoint?">
        <p className="text-muted">
          <Mono className="break-all text-text">{deleting?.url}</Mono> stops receiving events immediately, including retries already scheduled. This cannot be undone.
        </p>
        {remove.error && (
          <div className="mt-3">
            <ErrorNote error={remove.error} />
          </div>
        )}
        <div className="mt-5 flex justify-end gap-2">
          <Button onClick={() => setDeleting(null)}>Keep endpoint</Button>
          <Button variant="danger" busy={remove.isPending} onClick={() => deleting && remove.mutate(deleting)}>
            Delete endpoint
          </Button>
        </div>
      </Dialog>
    </>
  );
}
