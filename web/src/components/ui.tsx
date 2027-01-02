import { Check, CircleAlert, CircleCheck, CircleDashed, CircleSlash, Clock, Copy, Loader2 } from "lucide-react";
import { type ButtonHTMLAttributes, type ReactNode, useEffect, useRef, useState } from "react";
import { ApiError } from "../lib/api";
import { words } from "../lib/format";

type ButtonProps = ButtonHTMLAttributes<HTMLButtonElement> & { variant?: "primary" | "secondary" | "danger" | "ghost"; busy?: boolean };

const variants = {
  primary: "bg-accent text-on-accent hover:bg-accent-hover border-transparent",
  secondary: "bg-surface text-text border-border-strong hover:bg-sunken",
  danger: "bg-surface text-fail border-border-strong hover:bg-sunken",
  ghost: "bg-transparent text-muted border-transparent hover:text-text hover:bg-sunken",
};

export function Button({ variant = "secondary", busy, children, className = "", disabled, ...rest }: ButtonProps) {
  return (
    <button
      type="button"
      {...rest}
      disabled={disabled || busy}
      className={`inline-flex h-9 items-center justify-center gap-1.5 rounded-control border px-3.5 font-semibold whitespace-nowrap transition-colors duration-100 active:translate-y-px disabled:cursor-not-allowed disabled:opacity-60 ${variants[variant]} ${className}`}
    >
      {busy && <Loader2 size={14} className="animate-spin" aria-hidden />}
      {children}
    </button>
  );
}

const tones = {
  ok: { color: "text-ok bg-[color-mix(in_srgb,var(--ok)_12%,var(--surface))]", icon: CircleCheck },
  fail: { color: "text-fail bg-[color-mix(in_srgb,var(--fail)_10%,var(--surface))]", icon: CircleAlert },
  pending: { color: "text-pending bg-[color-mix(in_srgb,var(--pending)_12%,var(--surface))]", icon: Clock },
  neutral: { color: "text-muted bg-sunken", icon: CircleDashed },
  off: { color: "text-muted bg-sunken", icon: CircleSlash },
} as const;

const toneOf: Record<string, keyof typeof tones> = {
  verified: "ok", delivered: "ok", succeeded: "ok", sent: "ok", active: "ok", enabled: "ok", live: "ok",
  failed: "fail", bounced: "fail", complained: "fail", blocked: "fail", undelivered: "fail", suspended: "fail",
  pending: "pending", queued: "pending",
  expired: "neutral", canceled: "off", skipped: "off", revoked: "off", disabled: "off",
};

/** Status is always an icon, a word and a colour together, on a tint of that colour. */
export function Status({ value }: { value: string }) {
  const tone = tones[toneOf[value] ?? "neutral"];
  const Icon = tone.icon;
  return (
    <span className={`inline-flex h-6 items-center gap-1 rounded-full pr-2.5 pl-2 text-[12px] font-semibold whitespace-nowrap ${tone.color}`}>
      <Icon size={13} strokeWidth={1.75} aria-hidden />
      {words(value)}
    </span>
  );
}

export function Mono({ children, className = "" }: { children: ReactNode; className?: string }) {
  return <span className={`font-mono text-[12px] ${className}`}>{children}</span>;
}

export function CopyButton({ value, label = "Copy" }: { value: string; label?: string }) {
  const [copied, setCopied] = useState(false);
  const timer = useRef<number>(undefined);
  useEffect(() => () => window.clearTimeout(timer.current), []);
  return (
    <button
      type="button"
      aria-label={copied ? "Copied" : label}
      title={copied ? "Copied" : label}
      onClick={async () => {
        await navigator.clipboard.writeText(value);
        setCopied(true);
        window.clearTimeout(timer.current);
        timer.current = window.setTimeout(() => setCopied(false), 1500);
      }}
      className="inline-flex size-6 shrink-0 items-center justify-center rounded-control text-muted hover:bg-sunken hover:text-text"
    >
      {copied ? <Check size={14} className="text-ok" aria-hidden /> : <Copy size={14} strokeWidth={1.75} aria-hidden />}
    </button>
  );
}

export function PageHeader({ title, description, action }: { title: string; description?: string; action?: ReactNode }) {
  return (
    <header className="mb-6 flex flex-wrap items-start justify-between gap-x-4 gap-y-3">
      {/* React moves this into the document head: each screen names its tab. */}
      <title>{`${title} · Twixt`}</title>
      <div>
        <h1 className="text-[26px] leading-8 font-semibold tracking-[-0.025em]">{title}</h1>
        {description && <p className="mt-1 max-w-[60ch] text-muted">{description}</p>}
      </div>
      {action}
    </header>
  );
}

export function Card({ children, className = "" }: { children: ReactNode; className?: string }) {
  // A wide table scrolls sideways inside its card on a narrow screen,
  // instead of widening the page. `relative` keeps visually hidden labels
  // inside the table (which are absolutely positioned) scrolling with it;
  // without it they sit outside the card and widen the page themselves.
  return <section className={`relative overflow-x-auto rounded-card border border-border bg-surface ${className}`}>{children}</section>;
}

/** Errors say what happened and what to do next. */
export function ErrorNote({ error, onRetry }: { error: unknown; onRetry?: () => void }) {
  const e = error instanceof ApiError ? error : null;
  return (
    <div role="alert" className="flex items-start gap-3 rounded-card border border-border bg-surface p-4">
      <CircleAlert size={16} className="mt-0.5 shrink-0 text-fail" aria-hidden />
      <div className="min-w-0 flex-1">
        <p className="font-medium">{e?.message ?? "Something went wrong."}</p>
        <p className="text-muted">{e?.suggestion ?? "Try again in a moment."}</p>
        {e?.requestId && (
          <p className="mt-1 text-muted">
            Request <Mono>{e.requestId}</Mono>
          </p>
        )}
      </div>
      {onRetry && <Button onClick={onRetry}>Try again</Button>}
    </div>
  );
}

export function Empty({ title, children }: { title: string; children?: ReactNode }) {
  return (
    <div className="px-6 py-14 text-center">
      <p className="font-medium">{title}</p>
      {children && <div className="mx-auto mt-1 max-w-[52ch] text-muted">{children}</div>}
    </div>
  );
}

/** A placeholder with the shape of the rows it stands in for. */
export function SkeletonRows({ rows = 6, columns }: { rows?: number; columns: string[] }) {
  return (
    <div aria-hidden>
      {Array.from({ length: rows }, (_, r) => (
        <div key={r} className="flex h-11 items-center gap-4 border-b border-border px-4 last:border-b-0">
          {columns.map((w, c) => (
            <div key={c} className={`h-2.5 rounded-full bg-sunken ${w}`} />
          ))}
        </div>
      ))}
    </div>
  );
}

export function Dialog({ open, onClose, title, children }: { open: boolean; onClose: () => void; title: string; children: ReactNode }) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    if (open && !el.open) el.showModal();
    if (!open && el.open) el.close();
  }, [open]);
  return (
    <dialog
      ref={ref}
      onClose={onClose}
      onClick={(e) => e.target === ref.current && onClose()}
      aria-labelledby="dialog-title"
      className="m-auto w-[min(440px,calc(100vw-32px))] rounded-card border border-border bg-surface p-0 text-text shadow-[0_24px_64px_-16px_rgb(11_16_32/0.35)]"
    >
      {open && (
        <div className="p-5">
          <h2 id="dialog-title" className="mb-3 font-display text-[18px] font-semibold tracking-[-0.01em]">
            {title}
          </h2>
          {children}
        </div>
      )}
    </dialog>
  );
}
