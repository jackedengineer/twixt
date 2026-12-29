import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CircleCheck, Clock, Loader2, Plus } from "lucide-react";
import { type FormEvent, useEffect, useState } from "react";
import { type TopUp, type TopUpOptions, api } from "../lib/api";
import { loadCheckout, pay } from "../lib/checkout";
import { rupees } from "../lib/format";
import { useScope, useSession } from "../lib/session";
import { Button, Dialog, ErrorNote } from "./ui";

/** Rupees without the paise when there are none: ₹1,000. */
const whole = (amount: string) => rupees(amount).replace(/\.00$/, "");

const PRESETS = ["500", "1000", "2000", "5000"];

/** How a payment stands after the payment window closed. */
export type Outcome = { state: "confirming" | "added" | "late"; amount: string };

/** The button that adds money to the wallet, and the dialog and payment window it opens. */
export function AddMoney({ onOutcome }: { onOutcome: (o?: Outcome) => void }) {
  const { base } = useScope();
  const client = useQueryClient();
  const session = useSession();
  const [open, setOpen] = useState(false);
  const options = useQuery({
    queryKey: [base, "top_up_options"],
    queryFn: () => api<TopUpOptions>("GET", `${base}/top_ups/options`),
    staleTime: Infinity,
  });

  // Asks the API, which asks the provider. A payment is usually confirmed
  // at once; some banks take a few seconds longer.
  async function confirm(topUp: TopUp, tries: number): Promise<boolean> {
    for (let i = 0; i < tries; i++) {
      if (i > 0) await new Promise((r) => setTimeout(r, 2000));
      try {
        const now = await api<TopUp>("POST", `${base}/top_ups/${topUp.id}/check`);
        if (now.status === "paid") {
          await client.invalidateQueries({ queryKey: [base, "balance"] });
          return true;
        }
      } catch {
        // The payment is safe whatever happens here; try again.
      }
    }
    return false;
  }

  async function checkout(topUp: TopUp) {
    const amount = topUp.amount.amount;
    // A modal dialog sits above everything else on the page, the payment
    // window included, so it has to go first.
    setOpen(false);
    onOutcome();
    const reported = await pay(topUp.checkout!, session.data?.user.email ?? "");
    if (reported) onOutcome({ state: "confirming", amount });
    // Someone who paid in their bank's app may close the window before it
    // notices, so look once even then.
    if (await confirm(topUp, reported ? 10 : 1)) onOutcome({ state: "added", amount });
    else if (reported) onOutcome({ state: "late", amount });
  }

  if (!options.data?.available) return null;
  return (
    <>
      <Button variant="primary" onClick={() => setOpen(true)}>
        <Plus size={14} aria-hidden /> Add money
      </Button>
      <Dialog open={open} onClose={() => setOpen(false)} title="Add money">
        <Form options={options.data} onReady={checkout} onClose={() => setOpen(false)} />
      </Dialog>
    </>
  );
}

function Form({ options, onReady, onClose }: { options: TopUpOptions; onReady: (t: TopUp) => void; onClose: () => void }) {
  const { base } = useScope();
  const [amount, setAmount] = useState("1000");
  const min = Number(options.minimum.amount);
  const max = Number(options.maximum.amount);
  // Fetched while the amount is being chosen, so the window opens at once.
  // A failure is reported when it matters, below.
  useEffect(() => {
    loadCheckout().catch(() => {});
  }, []);
  const start = useMutation({
    mutationFn: async () => {
      await loadCheckout();
      return api<TopUp>("POST", `${base}/top_ups`, { amount });
    },
    onSuccess: onReady,
  });
  const valid = /^\d+(\.\d{1,2})?$/.test(amount) && Number(amount) >= min && Number(amount) <= max;
  const choose = (value: string) => {
    setAmount(value);
    start.reset();
  };

  return (
    <form
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        if (valid) start.mutate();
      }}
    >
      <label htmlFor="top-up-amount" className="mb-1 block font-medium">
        Amount
      </label>
      <div className="relative">
        <span aria-hidden className="pointer-events-none absolute inset-y-0 left-2.5 flex items-center text-muted">
          ₹
        </span>
        <input
          id="top-up-amount"
          autoFocus
          required
          inputMode="decimal"
          autoComplete="off"
          value={amount}
          onChange={(e) => choose(e.target.value.replace(/[,\s₹]/g, ""))}
          aria-describedby="top-up-help"
          aria-invalid={amount !== "" && !valid}
          className="h-9 w-full rounded-control border border-border-strong bg-surface pr-2.5 pl-6 text-[15px] font-medium tabular-nums"
        />
      </div>
      <div className="mt-2 grid grid-cols-4 gap-2">
        {PRESETS.map((p) => (
          <button
            key={p}
            type="button"
            aria-pressed={amount === p}
            onClick={() => choose(p)}
            className="h-8 rounded-control border border-border-strong font-medium tabular-nums transition-colors duration-100 hover:bg-sunken aria-pressed:border-accent aria-pressed:text-accent"
          >
            {whole(p)}
          </button>
        ))}
      </div>
      <p id="top-up-help" className={`mt-2 text-[12px] ${amount !== "" && !valid ? "text-fail" : "text-muted"}`}>
        From {whole(options.minimum.amount)} to {whole(options.maximum.amount)}. Pay by UPI, card or net banking, through Razorpay.
      </p>
      {start.error && (
        <div className="mt-4">
          <ErrorNote error={start.error} />
        </div>
      )}
      <div className="mt-5 flex justify-end gap-2">
        <Button onClick={onClose}>Cancel</Button>
        <Button type="submit" variant="primary" busy={start.isPending} disabled={!valid}>
          Continue to payment
        </Button>
      </div>
    </form>
  );
}

const notices = {
  confirming: { icon: Loader2, tone: "text-pending animate-spin", title: () => "Confirming your payment", text: "This usually takes a few seconds." },
  added: { icon: CircleCheck, tone: "text-ok", title: (a: string) => `${rupees(a)} added`, text: "It is ready to spend." },
  late: {
    icon: Clock,
    tone: "text-pending",
    title: () => "Your payment is still being confirmed",
    text: "It will be added by itself, and you can leave this page. There is no need to pay again.",
  },
} as const;

/** What became of the payment. The region stays mounted so that a screen reader announces each change. */
export function PaymentNotice({ outcome }: { outcome?: Outcome }) {
  const n = outcome && notices[outcome.state];
  return (
    <div role="status">
      {n && (
        <div className="mb-6 flex items-start gap-3 rounded-card border border-border bg-surface p-4">
          <n.icon size={16} className={`mt-0.5 shrink-0 ${n.tone}`} aria-hidden />
          <div>
            <p className="font-medium">{n.title(outcome.amount)}</p>
            <p className="text-muted">{n.text}</p>
          </div>
        </div>
      )}
    </div>
  );
}
