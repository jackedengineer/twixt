import { Ban, Globe, KeyRound, ListTree, LogOut, Menu, Pencil, Rocket, ShieldCheck, WalletMinimal, Webhook, X } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { Link, NavLink, Navigate, Outlet, useLocation, useNavigate } from "react-router";
import { RenameProject } from "../components/rename-project";
import { ErrorNote } from "../components/ui";
import type { Mode } from "../lib/api";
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
  const { projectId, mode, home } = useScope();
  const navigate = useNavigate();
  const location = useLocation();
  const signOut = useSignOut();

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
      <header className="flex h-12 items-center gap-2 border-b border-border bg-sunken px-3 md:hidden">
        <button
          ref={menuButton}
          type="button"
          aria-label="Menu"
          aria-expanded={menuOpen}
          aria-controls="sidebar"
          onClick={() => setMenuOpen(true)}
          className="inline-flex size-9 items-center justify-center rounded-control text-muted hover:bg-surface hover:text-text"
        >
          <Menu size={18} strokeWidth={1.75} aria-hidden />
        </button>
        <span className="text-[15px] font-semibold tracking-[-0.01em]">Twixt</span>
        <span className="min-w-0 flex-1 truncate text-right text-muted">{project.name}</span>
      </header>
      <div className="flex min-h-0 flex-1">
        {menuOpen && <div aria-hidden className="fixed inset-0 z-30 bg-black/40 md:hidden" onClick={() => setMenuOpen(false)} />}
        <aside
          id="sidebar"
          ref={drawer}
          className={`${menuOpen ? "fixed inset-y-0 left-0 z-40 flex w-[min(280px,85vw)]" : "hidden"} shrink-0 flex-col border-r border-border bg-sunken md:static md:z-auto md:flex md:w-60`}
        >
          <div className="border-b border-border p-3">
            <div className="mb-2 flex items-center justify-between px-1">
              <p className="text-[15px] font-semibold tracking-[-0.01em]">Twixt</p>
              <button
                type="button"
                aria-label="Close menu"
                onClick={() => {
                  setMenuOpen(false);
                  menuButton.current?.focus();
                }}
                className="inline-flex size-7 items-center justify-center rounded-control text-muted hover:bg-surface hover:text-text md:hidden"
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
                className="h-10 min-w-0 flex-1 rounded-control border border-border-strong bg-surface px-2 font-medium md:h-8"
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
                className="inline-flex size-10 shrink-0 items-center justify-center rounded-control text-muted hover:bg-surface hover:text-text md:size-8"
              >
                <Pencil size={14} strokeWidth={1.75} aria-hidden />
              </button>
            </div>
            <div role="group" aria-label="Mode" className="mt-2 grid grid-cols-2 gap-0.5 rounded-control border border-border-strong bg-surface p-0.5">
              {(["test", "live"] as const).map((m) => (
                <button
                  key={m}
                  type="button"
                  aria-pressed={mode === m}
                  onClick={() => go(projectId, m)}
                  className={`h-8 rounded-[4px] text-[12px] font-medium capitalize md:h-6 ${mode === m ? "bg-text text-bg" : "text-muted hover:text-text"}`}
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
                  `flex h-10 items-center gap-2 rounded-control px-2 font-medium md:h-8 ${isActive ? "bg-surface text-text shadow-[inset_0_0_0_1px_var(--border)]" : "text-muted hover:text-text"}`
                }
              >
                <Icon size={16} strokeWidth={1.5} aria-hidden />
                {label}
              </NavLink>
            ))}
          </nav>
          {session.operator && (
            <div className="p-2">
              <Link to="/admin" className="flex h-10 items-center gap-2 rounded-control px-2 font-medium text-muted hover:text-text md:h-8">
                <ShieldCheck size={16} strokeWidth={1.5} aria-hidden />
                Admin
              </Link>
            </div>
          )}
          <div className="flex items-center gap-2 border-t border-border p-3">
            <span className="min-w-0 flex-1 truncate text-muted" title={session.user.email}>
              {session.user.email}
            </span>
            <button
              type="button"
              aria-label="Sign out"
              title="Sign out"
              onClick={() => signOut().then(() => navigate("/sign-in"))}
              className="inline-flex size-9 items-center justify-center rounded-control text-muted hover:bg-surface hover:text-text md:size-6"
            >
              <LogOut size={14} strokeWidth={1.75} aria-hidden />
            </button>
          </div>
        </aside>
        <main className="min-w-0 flex-1 overflow-auto">
          <div className="mx-auto max-w-[1040px] px-4 py-6 md:px-8 md:py-8">
            <Outlet />
          </div>
        </main>
      </div>
      <RenameProject project={project} open={renaming} onClose={() => setRenaming(false)} />
    </div>
  );
}
