import { useLayoutEffect } from "react";
import { matchPath, NavLink, Outlet, useLocation, useMatches, useNavigationType } from "react-router";
import { useVersionQuery } from "../api/queries";
import { useAuth } from "../auth/AuthContext";
import type { Me } from "../auth/types";
import { shortCommitSHA } from "../features/templates/templateWorkflow";
import { buttonClass } from "../shared/buttonClass";
import { cn } from "@/lib/utils";

// A section that takes a capability is offered only to people who hold it:
// anyone else would land on a refusal.
const navItems: { to: string; label: string; capability?: keyof Me["global_capabilities"] }[] = [
  { to: "/stacks", label: "Stacks" },
  { to: "/templates", label: "Templates", capability: "can_read_templates" },
  { to: "/access", label: "Access", capability: "can_manage_platform_access" }
];

const isDebug = import.meta.env.DEV || import.meta.env.VITE_DEBUG === "true";

// What a route tells the shell about its page. canvas marks a page redesigned
// on openplan UI, whose white panels sit on the grey canvas; the rest keep the
// white page until they are redesigned too.
export type RouteHandle = { canvas?: boolean };

// The top bar's controls are openplan UI's 28px buttons, so they take its
// focus outline as every other control does (issue 355). subtle sets the
// links' muted colour, which preflight would otherwise leave as the body's.
const navLinkClass = buttonClass("subtle", "sm");

export default function AppShell() {
  const { me, logout, status } = useAuth();
  const canvas = useMatches().some((match) => (match.handle as RouteHandle | undefined)?.canvas === true);
  usePagesOpenAtTheirTop();

  return (
    <div className={cn("min-h-screen", canvas && "bg-canvas")} data-canvas={canvas || undefined}>
      <a
        href="#main-content"
        className="fixed top-2 left-2 z-50 -translate-y-16 rounded-lg bg-primary px-3 py-2 text-label text-primary-foreground transition-transform focus:translate-y-0"
      >
        Skip to content
      </a>
      {/* z-5 keeps the overlays that open over this bar above it, such as
          Base UI's popups (z-50). Its height is fixed, because a split page's
          rail sticks just under it. */}
      <header className="sticky top-0 z-5 flex h-top-bar items-center justify-between gap-6 border-b bg-background px-6">
        <div className="flex items-center gap-8">
          <div className="flex items-baseline gap-2">
            <span className="text-title">openplan</span>
            <RunningVersion />
          </div>
          <nav className="flex items-center gap-1" aria-label="Primary">
            {/* The section you are in is marked, with the muted fill its
                hover shows; NavLink sets aria-current="page" on it. */}
            {navItems.filter((item) => !item.capability || me?.global_capabilities[item.capability]).map((item) => (
              <NavLink
                key={item.to}
                to={item.to}
                className={({ isActive }) => cn(navLinkClass, isActive && "bg-muted text-foreground")}
              >
                {item.label}
              </NavLink>
            ))}
          </nav>
        </div>
        {/* openplan has one tenant, so the header names no tenant: the
            right side is who you are and the way out (#488). */}
        <div className="flex min-w-0 items-center gap-3 text-meta text-muted-foreground">
          {status === "loading" && <span>Loading...</span>}
          {me && (
            <>
              <span className="min-w-0 truncate" title={me.display_name}>
                {me.display_name}
              </span>
              <button type="button" className={buttonClass("outline", "sm")} onClick={logout}>
                Log out
              </button>
            </>
          )}
        </div>
      </header>
      {/* A canvas page takes the window's width: a stack (its sections
          included) is a split view whose rail undoes this padding to sit
          flush, the lists of stacks and templates and a template's page fill
          it, and the narrower ones (platform Access, attention, Create stack)
          cap themselves, loading included. */}
      <main className={cn("mx-auto w-full", canvas ? "p-8" : "max-w-7xl px-4 py-6")} id="main-content" tabIndex={-1}>
        <Outlet />
      </main>
      {isDebug && <DebugPanel />}
    </div>
  );
}

// The window keeps how far it is scrolled from one page to the next, so a page
// opened from far down a list would open halfway down. The browser's own Back
// and Forward go back to where the person was, and moving about within a page
// (a stack's templates and tabs, a template's tabs) moves nothing. Which page it
// is, is the address's first two parts, but for a run: a page of its own, opened
// from its template's runs.
function usePagesOpenAtTheirTop() {
  const arrivedBy = useNavigationType();
  const { pathname } = useLocation();
  const isRun = matchPath("/stacks/:stackId/templates/:stackTemplateId/runs/:runNumber", pathname) !== null;
  const page = isRun ? pathname : pathname.split("/").slice(1, 3).join("/");
  // Only opening the page counts, not how a later move within it was made.
  useLayoutEffect(() => {
    if (arrivedBy !== "POP") {
      window.scrollTo(0, 0);
    }
  }, [page]);
}

// Which openplan this is, for a bug report or to see that an upgrade landed. A
// release shows whole (v0.6.0), any other build as its commit, shortened as
// GitHub does, so that searching for it there finds it. It is the api's version,
// so its tooltip says so: the web files can't hold one of their own, since anyone
// can fetch them without signing in.
//
// It keeps its line and room for a short commit while there is no version to show,
// so nothing beside it moves when one arrives, and nothing is said if none does.
function RunningVersion() {
  const { data } = useVersionQuery();
  const version = data?.version;
  const isCommit = version !== undefined && /^[0-9a-f]{40}$/.test(version);
  return (
    <span
      className="min-w-14 font-mono text-meta whitespace-nowrap text-muted-foreground"
      title={version && `The API is running ${isCommit ? `commit ${version}` : version}`}
    >
      {(isCommit ? shortCommitSHA(version) : version) ?? <>&nbsp;</>}
    </span>
  );
}

function DebugPanel() {
  const { me, status } = useAuth();
  const rows: [label: string, value: string][] = [
    ["Auth status", status],
    ["User sub", me?.sub ?? "-"],
    ["Display name", me?.display_name ?? "-"],
    ["Tenant", me?.tenant_id ?? "-"],
    ["can_create_stack", me?.global_capabilities.can_create_stack.toString() ?? "-"],
    ["can_manage_templates", me?.global_capabilities.can_manage_templates.toString() ?? "-"],
    ["can_read_templates", me?.global_capabilities.can_read_templates.toString() ?? "-"],
    ["can_manage_platform_access", me?.global_capabilities.can_manage_platform_access.toString() ?? "-"]
  ];

  return (
    <details className="mx-6 my-8 border-t pt-4 font-mono text-meta">
      <summary className="cursor-pointer tracking-wide text-muted-foreground uppercase">IDs (debug)</summary>
      <dl className="mt-4 grid gap-2">
        {rows.map(([label, value]) => (
          <div key={label} className="flex gap-4">
            <dt className="w-36 shrink-0 text-muted-foreground">{label}</dt>
            <dd className="min-w-0 wrap-anywhere">{value}</dd>
          </div>
        ))}
      </dl>
    </details>
  );
}
