import { Ban, Globe, KeyRound, ListTree, LogOut, Rocket, WalletMinimal, Webhook } from "lucide-react";
import { NavLink, Navigate, Outlet, useLocation, useNavigate } from "react-router";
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
      <div className="flex min-h-0 flex-1">
        <aside className="flex w-60 shrink-0 flex-col border-r border-border bg-sunken">
          <div className="border-b border-border p-3">
            <p className="mb-2 px-1 text-[15px] font-semibold tracking-[-0.01em]">Twixt</p>
            <label className="sr-only" htmlFor="project">
              Project
            </label>
            <select
              id="project"
              value={projectId}
              onChange={(e) => go(e.target.value, mode)}
              className="h-8 w-full rounded-control border border-border-strong bg-surface px-2 font-medium"
            >
              {session.projects.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
            <div role="group" aria-label="Mode" className="mt-2 grid grid-cols-2 gap-0.5 rounded-control border border-border-strong bg-surface p-0.5">
              {(["test", "live"] as const).map((m) => (
                <button
                  key={m}
                  type="button"
                  aria-pressed={mode === m}
                  onClick={() => go(projectId, m)}
                  className={`h-6 rounded-[4px] text-[12px] font-medium capitalize ${mode === m ? "bg-text text-bg" : "text-muted hover:text-text"}`}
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
                  `flex h-8 items-center gap-2 rounded-control px-2 font-medium ${isActive ? "bg-surface text-text shadow-[inset_0_0_0_1px_var(--border)]" : "text-muted hover:text-text"}`
                }
              >
                <Icon size={16} strokeWidth={1.5} aria-hidden />
                {label}
              </NavLink>
            ))}
          </nav>
          <div className="flex items-center gap-2 border-t border-border p-3">
            <span className="min-w-0 flex-1 truncate text-muted" title={session.user.email}>
              {session.user.email}
            </span>
            <button
              type="button"
              aria-label="Sign out"
              title="Sign out"
              onClick={() => signOut().then(() => navigate("/sign-in"))}
              className="inline-flex size-6 items-center justify-center rounded-control text-muted hover:bg-surface hover:text-text"
            >
              <LogOut size={14} strokeWidth={1.75} aria-hidden />
            </button>
          </div>
        </aside>
        <main className="min-w-0 flex-1 overflow-auto">
          <div className="mx-auto max-w-[1040px] px-8 py-8">
            <Outlet />
          </div>
        </main>
      </div>
    </div>
  );
}
