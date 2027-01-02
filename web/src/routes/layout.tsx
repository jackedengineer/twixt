import { Ban, Globe, KeyRound, ListTree, LogOut, Menu, Pencil, Rocket, ShieldCheck, WalletMinimal, Webhook, X } from "lucide-react";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { Link, NavLink, Navigate, Outlet, useLocation, useNavigate } from "react-router";
import { RenameProject } from "../components/rename-project";
import { ErrorNote } from "../components/ui";
import { type Balance, type Mode, api } from "../lib/api";
import { rupees } from "../lib/format";
import { useScope, useSession, useSignOut } from "../lib/session";

const nav = [
  { to: "quickstart", label: "Quickstart", icon: Rocket },
  { to: "messages", label: "Messages", icon: ListTree },
  { to: "api-keys", label: "API keys", icon: KeyRound },
  { to: "domains", label: "Domains", icon: Globe },
  { to: "suppressions", label: "Suppressions", icon: Ban },
  { to: "webhooks", label: "Webhooks", icon: Webhook },
  { to: "wallet", label: "Wallet", icon: WalletMinimal },
];

export function Layout() {
  const { data: session, isPending, error, refetch } = useSession();
  const { projectId, mode, home, base } = useScope();
  const navigate = useNavigate();
  const location = useLocation();
  const signOut = useSignOut();
  // The same query the Wallet screen keeps fresh, so the two never disagree.
  const balance = useQuery({ queryKey: [base, "balance"], queryFn: () => api<Balance>("GET", `${base}/balance`), enabled: Boolean(projectId) });

  // On a narrow screen the sidebar is a drawer, closed until asked for. It
  // closes when you pick a destination, press Escape or tap outside it,
  // and focus goes back to the button that opened it.
  const [menuOpen, setMenuOpen] = useState(false);
  const [renaming, setRenaming] = useState(false);
  const menuButton = useRef<HTMLButtonElement>(null);
  const drawer = useRef<HTMLElement>(null);
  useEffect(() => setMenuOpen(false), [location.pathname]);
  useEffect(() => {
    if (!menuOpen) return;
    drawer.current?.querySelector<HTMLElement>("a[aria-current], a")?.focus();
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      setMenuOpen(false);
      menuButton.current?.focus();
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [menuOpen]);

  if (isPending) return null;
  if (error) {
    return (
      <main className="mx-auto max-w-[560px] p-10">
        <ErrorNote error={error} onRetry={() => refetch()} />
      </main>
    );
  }
  if (!session) return <Navigate to="/sign-in" replace />;
  const project = session.projects.find((p) => p.id === projectId);
  if (!project) return <Navigate to="/" replace />;

  // Switching project or mode keeps you on the same screen.
  const section = location.pathname.slice(home.length).split("/")[1] || "quickstart";
  const go = (p: string, m: Mode) => navigate(`/p/${p}/${m}/${section}`);

  return (
    <div className="flex min-h-dvh flex-col">
      {mode === "test" && (
        <div role="status" className="border-b border-strip-border bg-strip-bg px-4 py-1 text-center text-[12px] font-medium text-strip-text">
          Test mode. Nothing is sent and nothing is charged.
        </div>
      )}
      <header className="flex h-12 items-center gap-2 border-b border-border bg-surface px-3 md:hidden">
        <button
          ref={menuButton}
          type="button"
          aria-label="Menu"
          aria-expanded={menuOpen}
          aria-controls="sidebar"
          onClick={() => setMenuOpen(true)}
          className="inline-flex size-9 items-center justify-center rounded-control text-muted hover:bg-sunken hover:text-text"
        >
          <Menu size={18} strokeWidth={1.75} aria-hidden />
        </button>
        <span className="font-display text-[20px] leading-none font-semibold tracking-[-0.03em]">twixt</span>
        <span className="min-w-0 flex-1 truncate text-right text-muted">{project.name}</span>
      </header>
      <div className="flex min-h-0 flex-1">
        {menuOpen && <div aria-hidden className="fixed inset-0 z-30 bg-black/40 md:hidden" onClick={() => setMenuOpen(false)} />}
        <aside
          id="sidebar"
          ref={drawer}
          className={`${menuOpen ? "fixed inset-y-0 left-0 z-40 flex w-[min(280px,85vw)]" : "hidden"} shrink-0 flex-col border-r border-border bg-surface md:static md:z-auto md:flex md:w-60`}
        >
          <div className="p-3 pt-4">
            <div className="mb-4 flex items-center justify-between px-1">
              <p className="font-display text-[20px] leading-none font-semibold tracking-[-0.03em]">twixt</p>
              <button
                type="button"
                aria-label="Close menu"
                onClick={() => {
                  setMenuOpen(false);
                  menuButton.current?.focus();
                }}
                className="inline-flex size-7 items-center justify-center rounded-control text-muted hover:bg-sunken hover:text-text md:hidden"
              >
                <X size={16} strokeWidth={1.75} aria-hidden />
              </button>
            </div>
            <label className="sr-only" htmlFor="project">
              Project
            </label>
            <div className="flex items-center gap-1">
              <select
                id="project"
                value={projectId}
                onChange={(e) => go(e.target.value, mode)}
                className="h-10 min-w-0 flex-1 rounded-control border border-border-strong bg-surface px-2 font-medium md:h-9"
              >
                {session.projects.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
              </select>
              <button
                type="button"
                aria-label="Rename project"
                title="Rename project"
                onClick={() => setRenaming(true)}
                className="inline-flex size-10 shrink-0 items-center justify-center rounded-control text-muted hover:bg-sunken hover:text-text md:size-9"
              >
                <Pencil size={14} strokeWidth={1.75} aria-hidden />
              </button>
            </div>
            <div role="group" aria-label="Mode" className="mt-2 grid grid-cols-2 gap-0.5 rounded-control bg-sunken p-[3px]">
              {(["test", "live"] as const).map((m) => (
                <button
                  key={m}
                  type="button"
                  aria-pressed={mode === m}
                  onClick={() => go(projectId, m)}
                  className={`h-8 rounded-[6px] text-[13px] font-semibold capitalize md:h-7 ${mode === m ? `bg-surface shadow-[0_1px_2px_rgb(11_16_32/0.14)] ${m === "live" ? "text-ok" : "text-text"}` : "text-muted hover:text-text"}`}
                >
                  {m}
                </button>
              ))}
            </div>
          </div>
          <nav aria-label="Main" className="flex-1 p-2">
            {nav.map(({ to, label, icon: Icon }) => (
              <NavLink
                key={to}
                to={`${home}/${to}`}
                className={({ isActive }) =>
                  `mb-0.5 flex h-10 items-center gap-2.5 rounded-control px-2.5 font-medium md:h-9 ${isActive ? "bg-[color-mix(in_srgb,var(--accent)_10%,var(--surface))] text-accent-hover" : "text-muted hover:bg-sunken hover:text-text"}`
                }
              >
                <Icon size={16} strokeWidth={1.5} aria-hidden />
                {label}
              </NavLink>
            ))}
          </nav>
          {session.operator && (
            <div className="p-2">
              <Link to="/admin" className="flex h-10 items-center gap-2.5 rounded-control px-2.5 font-medium text-muted hover:bg-sunken hover:text-text md:h-9">
                <ShieldCheck size={16} strokeWidth={1.5} aria-hidden />
                Admin
              </Link>
            </div>
          )}
          <Link to={`${home}/wallet`} className="mx-2 mb-2 block rounded-control px-2.5 py-2 hover:bg-sunken">
            <span className="block text-[12px] text-muted">Balance</span>
            <span className="block font-display text-[20px] leading-7 font-semibold tracking-[-0.02em] tabular-nums">{balance.data ? rupees(balance.data.available.amount) : "…"}</span>
          </Link>
          <div className="flex items-center gap-2 border-t border-border p-3">
            <span className="min-w-0 flex-1 truncate text-muted" title={session.user.email}>
              {session.user.email}
            </span>
            <button
              type="button"
              aria-label="Sign out"
              title="Sign out"
              onClick={() => signOut().then(() => navigate("/sign-in"))}
              className="inline-flex size-9 items-center justify-center rounded-control text-muted hover:bg-sunken hover:text-text md:size-6"
            >
              <LogOut size={14} strokeWidth={1.75} aria-hidden />
            </button>
          </div>
        </aside>
        <main className="min-w-0 flex-1 overflow-auto">
          <div className="mx-auto max-w-[1120px] px-4 py-6 md:px-10 md:py-9">
            <Outlet />
          </div>
        </main>
      </div>
      <RenameProject project={project} open={renaming} onClose={() => setRenaming(false)} />
    </div>
  );
}
