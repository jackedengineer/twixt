import { useQuery } from "@tanstack/react-query";
import { useParams } from "react-router";
import { DetailHeader, Facts, Raw, type Step, Timeline, Webhooks } from "../components/detail";
import { ErrorNote, Mono } from "../components/ui";
import { type Page, type TwixtEvent, type Verification, api } from "../lib/api";
import { rupees, words } from "../lib/format";
import { useScope } from "../lib/session";

// What an ending means and what to do about it, in one sentence each.
const reasons: Record<string, string> = {
  ttl_elapsed: "Nobody entered the code before it expired. Create a new verification to send a fresh code.",
  attempts_exhausted: "Five wrong codes were entered. Create a new verification to try again.",
  undeliverable: "No channel could reach this recipient. Check the number or address, or add another channel.",
  canceled_by_customer: "Your code canceled this verification.",
};

// Why a message was not sent or did not arrive, where the word is not enough.
const attemptReasons: Record<string, string> = {
  bounced_temporarily: "Bounced for now",
  recipient_suppressed: "The address is on your suppression list",
};

// Reports about a code after it was sent. They say what happened to the
// message, not how the verification ended.
const reports: Record<string, string> = {
  bounced: "The recipient's mail server returned the email.",
  complained: "The recipient marked the code as spam. Twixt will not send codes or email to this address again unless you remove it from your suppression list.",
};

export function VerificationDetail() {
  const { id = "" } = useParams();
  const { base, home } = useScope();
  const v = useQuery({ queryKey: [base, "verification", id], queryFn: () => api<Verification>("GET", `${base}/verifications/${id}`) });
  const events = useQuery({
    queryKey: [base, "events", id],
    queryFn: () => api<Page<TwixtEvent>>("GET", `${base}/events?object_id=${encodeURIComponent(id)}&limit=100`),
  });

  if (v.error) return <ErrorNote error={v.error} onRetry={() => v.refetch()} />;
  if (!v.data) return null;
  const ver = v.data;

  const steps: Step[] = [{ at: ver.created_at, label: "Accepted", detail: `Channels in order: ${ver.channels.join(", ")}` }];
  for (const a of ver.attempts) {
    const failed = a.status === "undelivered" || a.status === "failed";
    const skipped = a.status === "skipped";
    steps.push({
      at: a.sent_at ?? a.created_at,
      // Delivery, when it happens, is its own later step.
      label: `${words(a.channel)}: ${a.delivered_at ? "sent" : a.status}`,
      tone: failed ? "fail" : skipped ? "muted" : "ok",
      // A complaint comes after delivery and is its own later step.
      detail: [a.reason && a.reason !== "complained" && (attemptReasons[a.reason] ?? words(a.reason)), skipped ? "Not charged" : rupees(a.cost.amount)].filter(Boolean).join(" · "),
    });
    if (a.delivered_at) steps.push({ at: a.delivered_at, label: `${words(a.channel)}: delivered`, tone: "ok" });
  }
  for (const e of events.data?.data ?? []) {
    if (e.type === "verification.created") continue;
    const outcome = e.type.replace("verification.", "");
    steps.push({
      at: e.created_at,
      label: words(outcome),
      tone: outcome === "verified" ? "ok" : outcome === "failed" || outcome === "blocked" || outcome in reports ? "fail" : "muted",
      detail: reports[outcome] ?? (ver.reason ? (reasons[ver.reason] ?? words(ver.reason)) : undefined),
    });
  }

  const proven = ver.verified_to?.phone_number ?? ver.verified_to?.email;
  return (
    <>
      <DetailHeader mono back={`${home}/messages`} title={ver.to.phone_number ?? ver.to.email ?? ""} id={ver.id} status={ver.status} />
      <Facts
        items={[
          { label: "Proven address", value: proven ? <Mono>{proven}</Mono> : <span className="text-muted">None yet</span> },
          { label: "Messages sent", value: ver.attempts.filter((a) => a.status !== "skipped").length },
          { label: "Wrong codes entered", value: ver.checks.failed },
          { label: "Cost", value: rupees(ver.cost.amount) },
        ]}
      />
      <Timeline steps={steps} />
      <Webhooks events={events.data?.data} />
      <Raw value={ver} />
    </>
  );
}
