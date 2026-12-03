import { NavLink, Outlet, useMatches } from "react-router-dom";
import { useAuth } from "../auth/AuthContext";
import { Button, buttonVariants } from "@/components/ui/button";
import { cn } from "@/lib/utils";

const navItems: { to: string; label: string; manage?: true }[] = [
  { to: "/stacks", label: "Stacks" },
  { to: "/templates", label: "Templates" },
  // Only for people who manage platform access: anyone else would land on a refusal.
  { to: "/access", label: "Access", manage: true }
];

const isDebug = import.meta.env.DEV || import.meta.env.VITE_DEBUG === "true";

// What a route tells the shell about its page. canvas marks a page redesigned
// on openplan UI, whose white panels sit on the grey canvas; the rest keep the
// white page until they are redesigned too. split marks a canvas page drawn as
// a SplitView, whose rail runs flush to the window's edge, so the shell gives
// it no padding of its own.
export type RouteHandle = { canvas?: boolean; split?: boolean };

// Preflight leaves a link with the body's colour, so each link sets its own.
const navLinkClass = cn(
  buttonVariants({ variant: "ghost", size: "sm" }),
  "text-muted-foreground pointer-coarse:h-11"
);

export default function AppShell() {
  const { me, logout, status } = useAuth();
  const handles = useMatches().map((match) => (match.handle as RouteHandle | undefined) ?? {});
  const canvas = handles.some((handle) => handle.canvas === true);
  const split = handles.some((handle) => handle.split === true);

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
          <span className="text-wordmark">openplan</span>
          <nav className="flex items-center gap-1" aria-label="Primary">
            {/* The section you are in is marked, with the muted fill its
                hover shows; NavLink sets aria-current="page" on it. */}
            {navItems.filter((item) => !item.manage || me?.global_capabilities.can_manage_platform_access).map((item) => (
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
        <div className="flex min-w-0 items-center gap-3 text-body text-muted-foreground">
          {status === "loading" && <span>Loading...</span>}
          {me && (
            <>
              <span className="min-w-0 truncate" title={me.display_name}>
                {me.display_name}
              </span>
              <Button
                variant="outline"
                size="sm"
                className="pointer-coarse:h-11"
                onClick={logout}
              >
                Log out
              </Button>
            </>
          )}
        </div>
      </header>
      {/* A canvas page takes the window's width: Stacks, a stack and Templates
          are split views that pad their own panel side, and the narrower ones
          (Environment, Access, attention, Create stack) cap themselves,
          loading included. */}
      <main className={cn("mx-auto w-full", split ? undefined : canvas ? "p-8" : "max-w-7xl px-4 py-6")} id="main-content" tabIndex={-1}>
        <Outlet />
      </main>
      {isDebug && <DebugPanel />}
    </div>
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
    ["can_manage_platform_access", me?.global_capabilities.can_manage_platform_access.toString() ?? "-"]
  ];

  return (
    <details className="mx-4 my-8 border-t pt-4 font-mono text-caption md:mx-6">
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
