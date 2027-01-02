import { keepPreviousData, useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowLeft, CircleCheck } from "lucide-react";
import { type FormEvent, type ReactNode, useEffect, useState } from "react";
import { Link, Navigate } from "react-router";
import { Facts } from "../components/detail";
import { Button, Card, CopyButton, Dialog, Empty, ErrorNote, Mono, PageHeader, SkeletonRows, Status } from "../components/ui";
import { type AdminProject, type AdminSummary, type Page, api } from "../lib/api";
import { exact, rupees, when, words } from "../lib/format";
import { useSession } from "../lib/session";

const head = "h-10 px-4 text-left text-[11px] font-semibold whitespace-nowrap text-muted";
const cell = "px-4 py-2.5 whitespace-nowrap";
/** Columns a narrow screen leaves out. The buttons move under the account; the rest is in Manage. */
const wide = "hidden lg:table-cell";
const field = "h-9 w-full rounded-control border border-border-strong bg-surface px-2.5 placeholder:text-muted";
const presets = ["10", "50", "100", "200"];

/** Whose project it is: people recognise an address before a project's name. */
const ownerOf = (p: AdminProject) => p.owners[0] ?? p.name;

/** The screens of the people who run Twixt. For anyone else they do not exist. */
export function Admin() {
  const { data: session, isPending, error, refetch } = useSession();
  if (isPending) return null;
  if (error) {
    return (
      <main className="mx-auto max-w-[560px] p-10">
        <ErrorNote error={error} onRetry={() => refetch()} />
      </main>
    );
  }
  if (!session?.operator) return <Navigate to="/" replace />;
  return (
    <div className="min-h-dvh">
      <title>Admin · Twixt</title>
      <header className="border-b border-border bg-sunken">
        <div className="mx-auto flex h-12 max-w-[1040px] items-center gap-4 px-4 md:px-8">
          <span className="font-display text-[20px] leading-none font-semibold tracking-[-0.03em]">twixt</span>
          <Link to="/" className="ml-auto inline-flex h-9 items-center gap-1.5 font-medium text-muted hover:text-text">
            <ArrowLeft size={14} strokeWidth={1.75} aria-hidden />
            Your projects
          </Link>
        </div>
      </header>
      <main className="mx-auto max-w-[1040px] px-4 py-6 md:px-8 md:py-8">
        <Projects />
      </main>
    </div>
  );
}

type Open = { action: "credit" | "manage"; project: AdminProject };

function Projects() {
  const [text, setText] = useState("");
  const query = useSettled(text.trim());
  const [open, setOpen] = useState<Open>();
  const [done, setDone] = useState("");

  const summary = useQuery({ queryKey: ["admin", "summary"], queryFn: () => api<AdminSummary>("GET", "/admin/summary"), refetchInterval: 15_000 });
  const list = useInfiniteQuery({
    queryKey: ["admin", "projects", query],
    queryFn: ({ pageParam }) => {
      const params = new URLSearchParams({ limit: "25", q: query });
      if (pageParam) params.set("starting_after", pageParam);
      return api<Page<AdminProject>>("GET", `/admin/projects?${params}`);
    },
    initialPageParam: "",
    getNextPageParam: (last) => (last.has_more ? last.data.at(-1)?.id : undefined),
    placeholderData: keepPreviousData, // the table stays while a search runs
    refetchInterval: 15_000, // a new sign-up appears by itself
  });
  const rows = list.data?.pages.flatMap((p) => p.data) ?? [];
  const s = summary.data;
  const show = (action: Open["action"], project: AdminProject) => {
    setDone("");
    setOpen({ action, project });
  };
  const close = (message = "") => {
    setOpen(undefined);
    setDone(message);
  };

  return (
    <>
      <PageHeader title="Admin" description="Everyone who has signed up, newest first. They can send live straight away, as soon as their wallet has money." />
      <Facts
        items={[
          { label: "Accounts", value: s ? String(s.users) : "…" },
          { label: "Projects", value: s ? String(s.projects) : "…" },
          { label: "Sign-up credits given", value: s ? (s.signup_credit_slots ? `${s.signup_credits_given} of ${s.signup_credit_slots}` : "Off") : "…" },
        ]}
      />

      <input
        type="search"
        aria-label="Find a project"
        placeholder="Find by email, project name or project ID"
        value={text}
        maxLength={100}
        onChange={(e) => setText(e.target.value)}
        className={`${field} mb-3 max-w-[360px]`}
      />
      <div role="status">
        {done && (
          <p className="mb-3 flex items-center gap-2 font-medium">
            <CircleCheck size={16} className="shrink-0 text-ok" aria-hidden />
            {done}
          </p>
        )}
      </div>

      {list.error ? (
        <ErrorNote error={list.error} onRetry={() => list.refetch()} />
      ) : (
        <Card>
          {list.isPending ? (
            <SkeletonRows rows={5} columns={["flex-1", "w-16", "w-16", "w-16", "w-20"]} />
          ) : rows.length === 0 ? (
            <Empty title={query ? "Nothing matches" : "Nobody has signed up yet"}>
              {query && "Ask them which address they signed in with, and check they have signed in at least once."}
            </Empty>
          ) : (
            <table className="w-full border-collapse lg:min-w-[820px]">
              <thead>
                <tr className="border-b border-border">
                  <th className={`${head} w-full`}>Account</th>
                  <th className={`${head} text-right`}>Balance</th>
                  <th className={`${head} ${wide} text-right`}>Daily limit</th>
                  <th className={`${head} ${wide} text-right`}>Sent, 7 days</th>
                  <th className={`${head} ${wide}`}>Live sending</th>
                  <th className={`${head} ${wide}`}>
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {rows.map((p) => (
                  <tr key={p.id} className="border-b border-border last:border-b-0">
                    <td className={`${cell} max-w-0`}>
                      <p className="truncate font-medium" title={p.owners.join(", ")}>
                        {ownerOf(p)}
                        {p.owners.length > 1 && <span className="font-normal text-muted"> and {p.owners.length - 1} more</span>}
                      </p>
                      <p className="truncate text-[12px] text-muted" title={`Created ${exact(p.created_at)}`}>
                        {p.name} · {when(p.created_at)}
                      </p>
                      <div className="mt-2 flex items-center gap-1 lg:hidden">
                        <Actions project={p} show={show} />
                        {!p.live && <Status value="suspended" />}
                      </div>
                    </td>
                    <td className={`${cell} text-right align-top font-medium tabular-nums lg:align-middle`}>{rupees(p.available.amount)}</td>
                    <td className={`${cell} ${wide} text-right tabular-nums`}>{rupees(p.daily_spend_limit.amount)}</td>
                    <td className={`${cell} ${wide} text-right tabular-nums`}>
                      {p.sending.sent}
                      <Trouble {...p.sending} />
                    </td>
                    <td className={`${cell} ${wide}`} title={p.suspension ? words(p.suspension.reason) : undefined}>
                      <Status value={p.live ? "live" : "suspended"} />
                    </td>
                    <td className={`${cell} ${wide} text-right`}>
                      <span className="inline-flex gap-1">
                        <Actions project={p} show={show} />
                      </span>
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

      <Dialog open={open?.action === "credit"} onClose={() => open?.action === "credit" && close()} title="Add credit">
        {open && <AddCredit project={open.project} onDone={close} />}
      </Dialog>
      <Dialog open={open?.action === "manage"} onClose={() => open?.action === "manage" && close()} title="Manage project">
        {open && <Manage project={open.project} onDone={close} />}
      </Dialog>
    </>
  );
}

function Actions({ project: p, show }: { project: AdminProject; show: (action: Open["action"], project: AdminProject) => void }) {
  return (
    <>
      <Button aria-label={`Add credit to ${ownerOf(p)}, ${p.name}`} onClick={() => show("credit", p)}>
        Add credit
      </Button>
      <Button variant="ghost" aria-label={`Manage ${ownerOf(p)}, ${p.name}`} onClick={() => show("manage", p)}>
        Manage
      </Button>
    </>
  );
}

/** What went wrong with a project's messages, when anything did. */
function Trouble({ bounced, complained }: AdminProject["sending"]) {
  const parts = [bounced && `${bounced} bounced`, complained && `${complained} spam`].filter(Boolean);
  if (parts.length === 0) return null;
  return <span className="block text-[12px] text-fail">{parts.join(", ")}</span>;
}

/** The value once it has stopped changing, so typing does not search on every letter. */
function useSettled(value: string) {
  const [settled, setSettled] = useState(value);
  useEffect(() => {
    const t = setTimeout(() => setSettled(value), 250);
    return () => clearTimeout(t);
  }, [value]);
  return settled;
}

/** A change to a project. The lists are fetched again before it counts as done. */
function useChange(project: AdminProject, onDone: (p: AdminProject) => void) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ path, body }: { path: string; body?: unknown }) => api<AdminProject>("POST", `/admin/projects/${project.id}/${path}`, body),
    onSuccess: async (p) => {
      await client.invalidateQueries({ queryKey: ["admin"] });
      onDone(p);
    },
  });
}

function Who({ project }: { project: AdminProject }) {
  return (
    <div className="mb-4 rounded-control border border-border bg-sunken px-3 py-2">
      <p className="font-medium break-words">{project.owners.join(", ") || project.name}</p>
      <p className="text-[12px] text-muted">
        {project.name} · {rupees(project.available.amount)} in the wallet
      </p>
    </div>
  );
}

function AddCredit({ project, onDone }: { project: AdminProject; onDone: (message?: string) => void }) {
  const [amount, setAmount] = useState("50");
  // One per opening of the dialog, so a second click cannot add it twice.
  const [reference] = useState(() => crypto.randomUUID());
  const add = useChange(project, (p) => onDone(`${rupees(toPaise(amount))} added for ${ownerOf(p)}. The wallet holds ${rupees(p.available.amount)}.`));
  const valid = /^\d{1,4}(\.\d{1,2})?$/.test(amount) && Number(amount) > 0 && Number(amount) <= 1000;
  const choose = (v: string) => {
    setAmount(v);
    add.reset();
  };

  return (
    <form
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        if (valid) add.mutate({ path: "credit", body: { amount, reference } });
      }}
    >
      <Who project={project} />
      <div role="group" aria-label="Common amounts" className="grid grid-cols-4 gap-2">
        {presets.map((v) => (
          <button
            key={v}
            type="button"
            aria-pressed={amount === v}
            onClick={() => choose(v)}
            className={`h-10 rounded-control border font-medium tabular-nums ${amount === v ? "border-accent text-accent" : "border-border-strong hover:bg-sunken"}`}
          >
            ₹{v}
          </button>
        ))}
      </div>
      <Amount label="Amount in rupees" help="Up to ₹1,000 at a time. It shows in their wallet as “Credit from Twixt”." value={amount} onChange={choose} />
      {add.error && (
        <div className="mt-4">
          <ErrorNote error={add.error} />
        </div>
      )}
      <Buttons>
        <Button onClick={() => onDone()}>Cancel</Button>
        <Button type="submit" variant="primary" busy={add.isPending} disabled={!valid}>
          {valid ? `Add ${rupees(toPaise(amount))}` : "Add credit"}
        </Button>
      </Buttons>
    </form>
  );
}

function Manage({ project, onDone }: { project: AdminProject; onDone: (message?: string) => void }) {
  const [limit, setLimit] = useState(project.daily_spend_limit.amount.replace(/\.00$/, ""));
  const save = useChange(project, (p) => onDone(`${ownerOf(p)} may now spend ${rupees(p.daily_spend_limit.amount)} a day.`));
  const sending = useChange(project, (p) => onDone(p.live ? `Live sending is back on for ${ownerOf(p)}.` : `Live sending is suspended for ${ownerOf(p)}.`));
  const valid = /^\d{1,5}(\.\d{1,2})?$/.test(limit) && Number(limit) <= 10_000;
  const error = save.error ?? sending.error;

  return (
    <>
      <Who project={project} />
      <p className="mb-4 flex items-center gap-2 text-muted">
        <Mono className="truncate">{project.id}</Mono>
        <CopyButton value={project.id} label="Copy ID" />
      </p>
      <form
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          if (valid) save.mutate({ path: "spend_limit", body: { amount: limit } });
        }}
      >
        <div className="flex items-end gap-2">
          <div className="flex-1">
            <Amount label="Daily limit in rupees" value={limit} onChange={setLimit} />
          </div>
          <Button type="submit" busy={save.isPending} disabled={!valid || sending.isPending}>
            Save limit
          </Button>
        </div>
      </form>
      <div className="mt-5 border-t border-border pt-4">
        <p className="font-medium">Live sending</p>
        <p className="mt-0.5 text-muted">
          {project.suspension
            ? `Suspended ${when(project.suspension.suspended_at)}: ${words(project.suspension.reason).toLowerCase()}. Resuming starts its sending checks afresh.`
            : `${project.sending.sent} sent in the last 7 days, ${project.sending.bounced} bounced, ${project.sending.complained} marked as spam. Suspending refuses its live messages at once. Test mode and the money in the wallet are not touched.`}
        </p>
        <Button
          variant={project.live ? "danger" : "secondary"}
          className="mt-3"
          busy={sending.isPending}
          disabled={save.isPending}
          onClick={() => sending.mutate({ path: project.live ? "suspend" : "resume" })}
        >
          {project.live ? "Suspend live sending" : "Resume live sending"}
        </Button>
      </div>
      {error && (
        <div className="mt-4">
          <ErrorNote error={error} />
        </div>
      )}
      <Buttons>
        <Button onClick={() => onDone()}>Close</Button>
      </Buttons>
    </>
  );
}

function Amount({ label, help, value, onChange }: { label: string; help?: string; value: string; onChange: (v: string) => void }) {
  return (
    <div className="mt-4">
      <label htmlFor="amount" className="mb-1 block font-medium">
        {label}
      </label>
      <input
        id="amount"
        inputMode="decimal"
        autoComplete="off"
        value={value}
        onChange={(e) => onChange(e.target.value.trim())}
        aria-describedby={help && "amount-help"}
        className={`${field} tabular-nums`}
      />
      {help && (
        <p id="amount-help" className="mt-1 text-[12px] text-muted">
          {help}
        </p>
      )}
    </div>
  );
}

const Buttons = ({ children }: { children: ReactNode }) => <div className="mt-5 flex justify-end gap-2">{children}</div>;

/** "50" → "50.00", for display. */
const toPaise = (amount: string) => {
  const [whole = "0", fraction = ""] = amount.split(".");
  return `${whole}.${fraction.padEnd(2, "0")}`;
};
