import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ChevronRight, Plus } from "lucide-react";
import { type FormEvent, useState } from "react";
import { Button, Card, CopyButton, Dialog, Empty, ErrorNote, Mono, PageHeader, SkeletonRows, Status } from "../components/ui";
import { type Domain, type Page, api } from "../lib/api";
import { exact, when } from "../lib/format";
import { useScope } from "../lib/session";

const head = "h-8 px-4 text-left text-[12px] font-medium whitespace-nowrap text-muted";

const guidance: Record<Domain["status"], string> = {
  pending: "Add these records with your DNS host, exactly as shown. Twixt looks for them about once a minute; DNS changes can take from minutes to a few hours to show.",
  failed: "The records were not found in time, or were removed. Start again to get a new set of records.",
  verified: "",
};

function Records({ domain }: { domain: Domain }) {
  return (
    <table className="w-full table-fixed border-collapse">
      <thead>
        <tr className="border-b border-border">
          <th className={`${head} w-20`}>Type</th>
          <th className={`${head} w-[55%]`}>Name</th>
          <th className={head}>Value</th>
        </tr>
      </thead>
      <tbody>
        {domain.dns_records.map((r) => (
          <tr key={r.name} className="border-b border-border last:border-b-0">
            <td className="h-9 px-4">
              <Mono>{r.type}</Mono>
            </td>
            {[r.name, r.value].map((v, i) => (
              <td key={i} className="h-9 px-4">
                <div className="flex items-center gap-1">
                  <span className="min-w-0 truncate" title={v}>
                    <Mono>{v}</Mono>
                  </span>
                  <CopyButton value={v} label={i === 0 ? "Copy name" : "Copy value"} />
                </div>
              </td>
            ))}
          </tr>
        ))}
      </tbody>
    </table>
  );
}

export function Domains() {
  const { base, mode } = useScope();
  const client = useQueryClient();
  const queryKey = [base, "domains"];
  const domains = useQuery({
    queryKey,
    queryFn: () => api<Page<Domain>>("GET", `${base}/domains`),
    // A pending domain can become verified at any moment.
    refetchInterval: (q) => (q.state.data?.data.some((d) => d.status === "pending") ? 10_000 : false),
  });

  const [creating, setCreating] = useState(false);
  const [name, setName] = useState("");
  const [deleting, setDeleting] = useState<Domain | null>(null);
  const refresh = () => client.invalidateQueries({ queryKey });

  const closeCreate = () => {
    setCreating(false);
    setName("");
    create.reset();
  };
  const create = useMutation({
    mutationFn: (domain: string) => api<Domain>("POST", `${base}/domains`, { name: domain }),
    onSuccess: () => {
      closeCreate();
      return refresh();
    },
  });
  // Also restarts a failed domain: adding it again is how that is done.
  const restart = useMutation({ mutationFn: (d: Domain) => api<Domain>("POST", `${base}/domains`, { name: d.name }), onSuccess: refresh });
  const check = useMutation({ mutationFn: (d: Domain) => api<Domain>("POST", `${base}/domains/${d.id}/verify`), onSuccess: refresh });
  const remove = useMutation({
    mutationFn: (d: Domain) => api("DELETE", `${base}/domains/${d.id}`),
    onSuccess: () => {
      setDeleting(null);
      return refresh();
    },
  });
  const acting = (m: typeof check, d: Domain) => m.isPending && m.variables?.id === d.id;

  return (
    <>
      <PageHeader
        title="Domains"
        description={
          mode === "live"
            ? "Live email must be sent from a domain you have verified here, or a subdomain of one."
            : "Test email can be sent from any address. Test domains register nothing and verify on the first check, so you can rehearse the steps."
        }
        action={
          <Button variant="primary" onClick={() => setCreating(true)}>
            <Plus size={14} aria-hidden /> Add domain
          </Button>
        }
      />

      {domains.error ? (
        <ErrorNote error={domains.error} onRetry={() => domains.refetch()} />
      ) : domains.isPending ? (
        <Card className="overflow-hidden">
          <SkeletonRows rows={2} columns={["flex-1", "w-20", "w-16"]} />
        </Card>
      ) : domains.data.data.length === 0 ? (
        <Card>
          <Empty title="No domains yet">Add the domain your email comes from, such as acme.com. You will get three DNS records to publish.</Empty>
        </Card>
      ) : (
        <div className="flex flex-col gap-4">
          {domains.data.data.map((d) => (
            <Card key={d.id} className="overflow-hidden">
              <div className="flex h-11 items-center gap-4 border-b border-border px-4">
                <Mono className="min-w-0 truncate text-[13px] font-medium">{d.name}</Mono>
                <Status value={d.status} />
                <span className="ml-auto whitespace-nowrap text-muted" title={exact(d.verified_at ?? d.created_at)}>
                  {d.verified_at ? `Verified ${when(d.verified_at)}` : `Added ${when(d.created_at)}`}
                </span>
                <div className="flex items-center gap-1">
                  {d.status === "pending" && (
                    <Button className="h-7 px-2" busy={acting(check, d)} onClick={() => check.mutate(d)}>
                      Check now
                    </Button>
                  )}
                  {d.status === "failed" && (
                    <Button className="h-7 px-2" busy={acting(restart, d)} onClick={() => restart.mutate(d)}>
                      Start again
                    </Button>
                  )}
                  <Button variant="ghost" className="h-7 px-2" onClick={() => setDeleting(d)}>
                    Delete
                  </Button>
                </div>
              </div>
              {(check.error && check.variables?.id === d.id) || (restart.error && restart.variables?.id === d.id) ? (
                <div className="border-b border-border p-3">
                  <ErrorNote error={check.variables?.id === d.id && check.error ? check.error : restart.error} />
                </div>
              ) : null}
              {d.status === "verified" ? (
                <details className="group">
                  <summary className="flex h-9 cursor-pointer list-none items-center gap-1.5 px-4 text-muted hover:text-text [&::-webkit-details-marker]:hidden">
                    <ChevronRight size={14} aria-hidden className="group-open:rotate-90" />
                    DNS records
                  </summary>
                  <div className="border-t border-border">
                    <Records domain={d} />
                  </div>
                </details>
              ) : (
                <>
                  <p className={`px-4 py-2.5 text-muted ${d.status === "pending" ? "border-b border-border" : ""}`}>{guidance[d.status]}</p>
                  {d.status === "pending" && <Records domain={d} />}
                </>
              )}
            </Card>
          ))}
        </div>
      )}

      <Dialog open={creating} onClose={closeCreate} title="Add a domain">
        <form
          onSubmit={(e: FormEvent) => {
            e.preventDefault();
            create.mutate(name.trim());
          }}
        >
          <label htmlFor="domain-name" className="mb-1 block font-medium">
            Domain
          </label>
          <input
            id="domain-name"
            autoFocus
            required
            maxLength={253}
            autoCapitalize="none"
            autoCorrect="off"
            spellCheck={false}
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="acme.com"
            className="h-8 w-full rounded-control border border-border-strong bg-surface px-2.5 font-mono text-[12px] placeholder:text-muted"
          />
          <p className="mt-1 text-[12px] text-muted">
            The part after the @ in your sender address. A subdomain such as mail.acme.com keeps this mail separate from your other email.
          </p>
          {create.error && (
            <div className="mt-3">
              <ErrorNote error={create.error} />
            </div>
          )}
          <div className="mt-5 flex justify-end gap-2">
            <Button onClick={closeCreate}>Cancel</Button>
            <Button type="submit" variant="primary" busy={create.isPending} disabled={!name.trim()}>
              Add domain
            </Button>
          </div>
        </form>
      </Dialog>

      <Dialog open={deleting !== null} onClose={() => setDeleting(null)} title="Delete this domain?">
        <p className="text-muted">
          {mode === "live" ? "Live email can no longer be sent from " : "This removes "}
          <Mono className="break-all text-text">{deleting?.name}</Mono>
          {mode === "live" ? " or its subdomains. You can then remove its DNS records." : " from test mode."}
        </p>
        {remove.error && (
          <div className="mt-3">
            <ErrorNote error={remove.error} />
          </div>
        )}
        <div className="mt-5 flex justify-end gap-2">
          <Button onClick={() => setDeleting(null)}>Keep domain</Button>
          <Button variant="danger" busy={remove.isPending} onClick={() => deleting && remove.mutate(deleting)}>
            Delete domain
          </Button>
        </div>
      </Dialog>
    </>
  );
}
