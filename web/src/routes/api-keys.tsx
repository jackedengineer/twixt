import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import { type FormEvent, useState } from "react";
import { Button, Card, CopyButton, Dialog, Empty, ErrorNote, Mono, PageHeader, SkeletonRows, Status } from "../components/ui";
import { type ApiKey, type Page, api } from "../lib/api";
import { exact, when } from "../lib/format";
import { useScope } from "../lib/session";

const head = "h-10 px-4 text-left text-[11px] font-semibold whitespace-nowrap text-muted";
const cell = "h-12 px-4 whitespace-nowrap";

export function ApiKeys() {
  const { base, mode } = useScope();
  const client = useQueryClient();
  const queryKey = [base, "api-keys"];
  const keys = useQuery({ queryKey, queryFn: () => api<Page<ApiKey>>("GET", `${base}/api_keys`) });

  const [creating, setCreating] = useState(false);
  const [name, setName] = useState("");
  const [revoking, setRevoking] = useState<ApiKey | null>(null);

  const create = useMutation({
    mutationFn: () => api<ApiKey>("POST", `${base}/api_keys`, { name }),
    onSuccess: () => client.invalidateQueries({ queryKey }),
  });
  const revoke = useMutation({
    mutationFn: (key: ApiKey) => api<ApiKey>("POST", `${base}/api_keys/${key.id}/revoke`),
    onSuccess: () => {
      setRevoking(null);
      return client.invalidateQueries({ queryKey });
    },
  });

  const closeCreate = () => {
    setCreating(false);
    setName("");
    create.reset(); // forget the secret
  };
  const prefix = `sk_${mode}_`;

  return (
    <>
      <PageHeader
        title="API keys"
        description={`Keys for ${mode} mode. A key is shown once, when you create it. Twixt stores only a hash and cannot show it again.`}
        action={
          <Button variant="primary" onClick={() => setCreating(true)}>
            <Plus size={14} aria-hidden /> Create key
          </Button>
        }
      />
      {keys.error ? (
        <ErrorNote error={keys.error} onRetry={() => keys.refetch()} />
      ) : (
        <Card>
          <table className="w-full min-w-[560px] border-collapse md:min-w-0">
            <thead>
              <tr className="border-b border-border">
                <th className={`${head} w-full`}>Name</th>
                <th className={head}>Key</th>
                <th className={head}>Status</th>
                <th className={head}>Last used</th>
                <th className={head}>Created</th>
                <th className={head}>
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {keys.data?.data.map((k) => (
                <tr key={k.id} className="border-b border-border last:border-b-0">
                  <td className={`${cell} max-w-0 truncate font-medium ${k.revoked_at ? "text-muted line-through" : ""}`}>{k.name}</td>
                  <td className={cell}>
                    <Mono className="text-muted">
                      {prefix}…{k.last_four}
                    </Mono>
                  </td>
                  <td className={cell}>
                    <Status value={k.revoked_at ? "revoked" : "active"} />
                  </td>
                  <td className={`${cell} text-muted`} title={k.last_used_at ? exact(k.last_used_at) : undefined}>
                    {k.last_used_at ? when(k.last_used_at) : "Never"}
                  </td>
                  <td className={`${cell} text-muted`} title={exact(k.created_at)}>
                    {when(k.created_at)}
                  </td>
                  <td className={`${cell} text-right`}>
                    {!k.revoked_at && (
                      <Button variant="ghost" className="h-7 px-2" onClick={() => setRevoking(k)}>
                        Revoke
                      </Button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {keys.isPending && <SkeletonRows rows={3} columns={["flex-1", "w-28", "w-16", "w-16", "w-16"]} />}
          {keys.data?.data.length === 0 && <Empty title={`No ${mode} keys yet`}>Create one to call the API from your server.</Empty>}
        </Card>
      )}

      <Dialog open={creating} onClose={closeCreate} title={create.data ? "Copy your key now" : `Create a ${mode} key`}>
        {create.data?.secret ? (
          <>
            <p className="mb-3 text-muted">This is the only time the key is shown. Store it in your server&rsquo;s environment, never in code or a browser.</p>
            <div className="flex items-center gap-2 rounded-control border border-border bg-sunken py-1.5 pr-1.5 pl-3">
              <Mono className="min-w-0 flex-1 break-all">{create.data.secret}</Mono>
              <CopyButton value={create.data.secret} label="Copy key" />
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
            <label htmlFor="key-name" className="mb-1 block font-medium">
              Name
            </label>
            <input
              id="key-name"
              autoFocus
              required
              maxLength={120}
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="Production API server"
              className="h-9 w-full rounded-control border border-border-strong bg-surface px-2.5 placeholder:text-muted"
            />
            <p className="mt-1 text-[12px] text-muted">Name it after where it runs, so you know what breaks if you revoke it.</p>
            {create.error && (
              <div className="mt-3">
                <ErrorNote error={create.error} />
              </div>
            )}
            <div className="mt-5 flex justify-end gap-2">
              <Button onClick={closeCreate}>Cancel</Button>
              <Button type="submit" variant="primary" busy={create.isPending} disabled={!name.trim()}>
                Create key
              </Button>
            </div>
          </form>
        )}
      </Dialog>

      <Dialog open={revoking !== null} onClose={() => setRevoking(null)} title="Revoke this key?">
        <p className="text-muted">
          <span className="font-medium text-text">{revoking?.name}</span> stops working immediately. Anything still using it will get an authentication error. This cannot be undone.
        </p>
        {revoke.error && (
          <div className="mt-3">
            <ErrorNote error={revoke.error} />
          </div>
        )}
        <div className="mt-5 flex justify-end gap-2">
          <Button onClick={() => setRevoking(null)}>Keep key</Button>
          <Button variant="danger" busy={revoke.isPending} onClick={() => revoking && revoke.mutate(revoking)}>
            Revoke key
          </Button>
        </div>
      </Dialog>
    </>
  );
}
