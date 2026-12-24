import { useQuery } from "@tanstack/react-query";
import { useParams } from "react-router";
import { DetailHeader, Facts, Raw, Section, type Step, Timeline, Webhooks } from "../components/detail";
import { ErrorNote, Mono } from "../components/ui";
import { type Email, type EmailContent, type Page, type TwixtEvent, api } from "../lib/api";
import { rupees, words } from "../lib/format";
import { useScope } from "../lib/session";

export function EmailDetail() {
  const { id = "" } = useParams();
  const { base, home } = useScope();
  const e = useQuery({ queryKey: [base, "email", id], queryFn: () => api<Email>("GET", `${base}/emails/${id}`) });
  const content = useQuery({ queryKey: [base, "email-content", id], queryFn: () => api<EmailContent>("GET", `${base}/emails/${id}/content`) });
  const events = useQuery({
    queryKey: [base, "events", id],
    queryFn: () => api<Page<TwixtEvent>>("GET", `${base}/events?object_id=${encodeURIComponent(id)}&limit=100`),
  });

  if (e.error) return <ErrorNote error={e.error} onRetry={() => e.refetch()} />;
  if (!e.data) return null;
  const mail = e.data;

  const steps: Step[] = mail.events.map((ev) => {
    const what = ev.type.replace("email.", "");
    const problem = ev.bounce ?? ev.complaint ?? ev.failure;
    return {
      at: ev.occurred_at,
      label: ev.recipient ? `${words(what)}: ${ev.recipient}` : words(what),
      tone: problem ? "fail" : what === "queued" ? "muted" : "ok",
      detail: problem && (
        <>
          {ev.bounce && (
            <p>
              {words(ev.bounce.reason)} ({ev.bounce.type}). <Mono>{ev.bounce.smtp_response}</Mono>
            </p>
          )}
          {ev.failure && <p>{words(ev.failure.reason)}. Not charged.</p>}
          <p>{problem.suggestion}</p>
        </>
      ),
    };
  });

  const recipients = mail.to.length + mail.cc.length + mail.bcc.length;
  return (
    <>
      <DetailHeader back={`${home}/messages?kind=emails`} title={mail.subject} id={mail.id} status={mail.status} />
      <Facts
        items={[
          { label: "From", value: <span title={mail.from}>{mail.from}</span> },
          { label: "To", value: <span title={mail.to.join(", ")}>{mail.to[0]}{recipients > 1 && ` +${recipients - 1}`}</span> },
          { label: "Delivered", value: `${mail.events.filter((x) => x.type === "email.delivered").length} of ${recipients}` },
          {
            label: "Cost",
            value: mail.status === "failed" ? "Not charged" : mail.status === "queued" ? `${rupees(mail.cost.amount)} held` : rupees(mail.cost.amount),
          },
        ]}
      />
      <Timeline steps={steps} />
      <Section title="Body">
        {content.error ? (
          <div className="p-4">
            <ErrorNote error={content.error} onRetry={() => content.refetch()} />
          </div>
        ) : content.data?.html ? (
          // The sandbox runs no scripts and isolates the email from this page.
          <iframe title="Email body" sandbox="" srcDoc={content.data.html} className="h-80 w-full bg-white" />
        ) : (
          <pre className="overflow-auto p-4 font-mono text-[12px] leading-5 whitespace-pre-wrap">{content.data?.text ?? ""}</pre>
        )}
      </Section>
      <Webhooks events={events.data?.data} />
      <Raw value={mail} />
    </>
  );
}
