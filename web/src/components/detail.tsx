import { ArrowLeft } from "lucide-react";
import type { ReactNode } from "react";
import { Link } from "react-router";
import type { TwixtEvent } from "../lib/api";
import { exact, gap, when, words } from "../lib/format";
import { Card, CopyButton, Mono, Status } from "./ui";

export function DetailHeader({ back, title, id, status, mono }: { back: string; title: string; id: string; status: string; mono?: boolean }) {
  return (
    <header className="mb-6">
      <title>{`${title} · Twixt`}</title>
      <Link to={back} className="mb-3 inline-flex items-center gap-1 text-muted hover:text-text">
        <ArrowLeft size={14} aria-hidden /> Messages
      </Link>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
        <h1 className={mono ? "font-mono text-[20px] leading-8 font-medium" : "text-[26px] leading-8 font-semibold tracking-[-0.025em]"}>{title}</h1>
        <Status value={status} />
      </div>
      <div className="mt-1 flex items-center gap-1 text-muted">
        <Mono>{id}</Mono>
        <CopyButton value={id} label="Copy ID" />
      </div>
    </header>
  );
}

/** At most four facts across the top of a detail page. */
export function Facts({ items }: { items: { label: string; value: ReactNode }[] }) {
  return (
    <Card className="mb-6 grid grid-cols-2 divide-border md:grid-cols-4 md:divide-x">
      {items.map((f) => (
        <div key={f.label} className="min-w-0 px-4 py-3">
          <p className="text-[12px] text-muted">{f.label}</p>
          <div className="mt-0.5 truncate text-[15px] font-semibold">{f.value}</div>
        </div>
      ))}
    </Card>
  );
}

export interface Step {
  at: string;
  label: string;
  tone?: "ok" | "fail" | "muted";
  detail?: ReactNode;
  aside?: ReactNode;
}

const dot = { ok: "bg-ok", fail: "bg-fail", muted: "bg-border-strong" };

/** What happened, in order, with the time since the step before. */
export function Timeline({ steps }: { steps: Step[] }) {
  const sorted = [...steps].sort((a, b) => a.at.localeCompare(b.at));
  return (
    <Section title="Timeline">
      <ol className="px-4 py-2">
        {sorted.map((s, i) => {
          const previous = sorted[i - 1];
          return (
            <li key={i} className="relative grid grid-cols-[16px_1fr_auto] gap-x-3 py-2">
              {i < sorted.length - 1 && <span aria-hidden className="absolute top-5 bottom-[-8px] left-[7.5px] w-px bg-border" />}
              <span aria-hidden className={`relative mt-[7px] ml-1 size-2 rounded-full ${dot[s.tone ?? "muted"]}`} />
              <div className="min-w-0">
                <p className="font-medium">{s.label}</p>
                {s.detail && <div className="text-muted">{s.detail}</div>}
              </div>
              <div className="text-right text-muted">
                <p title={exact(s.at)}>{when(s.at)}</p>
                <p className="text-[12px]">{s.aside ?? (previous ? `+${gap(previous.at, s.at)}` : "")}</p>
              </div>
            </li>
          );
        })}
      </ol>
    </Section>
  );
}

export function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <Card className="mb-6">
      <h2 className="border-b border-border px-4 py-3 text-[11px] font-semibold tracking-[0.05em] text-muted uppercase">{title}</h2>
      {children}
    </Card>
  );
}

/** Which webhook endpoints were told about this message, and how it went. */
export function Webhooks({ events }: { events: TwixtEvent[] | undefined }) {
  const rows = (events ?? []).flatMap((e) => e.deliveries.map((d) => ({ e, d })));
  return (
    <Section title="Webhooks">
      {rows.length === 0 ? (
        <p className="px-4 py-3 text-muted">{events ? "No webhook endpoint was subscribed when this happened." : "Loading…"}</p>
      ) : (
        <table className="w-full">
          <tbody>
            {rows.map(({ e, d }) => (
              <tr key={d.id} className="border-b border-border last:border-b-0">
                <td className="h-12 px-4 whitespace-nowrap">
                  <Mono>{e.type}</Mono>
                </td>
                <td className="h-12 px-4 whitespace-nowrap">
                  <Status value={d.status} />
                </td>
                <td className="h-12 px-4 whitespace-nowrap text-muted">
                  {d.attempts} {d.attempts === 1 ? "attempt" : "attempts"}
                  {d.last_error && `, last: ${words(d.last_error)}`}
                  {d.next_attempt_at && `, next ${when(d.next_attempt_at)}`}
                </td>
                <td className="h-12 px-4 text-right text-muted">
                  <Mono>{d.endpoint_id}</Mono>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </Section>
  );
}

/** The raw object, one click away and never the default. */
export function Raw({ value }: { value: unknown }) {
  const json = JSON.stringify(value, null, 2);
  return (
    <details className="rounded-card border border-border bg-surface">
      <summary className="cursor-pointer px-4 py-2.5 text-[12px] font-medium text-muted select-none hover:text-text">Raw JSON</summary>
      <div className="relative border-t border-border">
        <div className="absolute top-2 right-2">
          <CopyButton value={json} label="Copy JSON" />
        </div>
        <pre className="overflow-auto p-4 font-mono text-[12px] leading-5">{json}</pre>
      </div>
    </details>
  );
}
