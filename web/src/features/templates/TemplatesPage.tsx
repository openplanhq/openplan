import { useEffect, useRef, useState } from "react";
import { Info, Plus } from "lucide-react";
import { Link, Outlet, useLocation, useOutletContext } from "react-router";
import { useTemplatesQuery } from "../../api/queries";
import { useAuth } from "../../auth/AuthContext";
import RequireCapability from "../../auth/RequireCapability";
import { useTenantID } from "../../auth/useTenantID";
import { buttonClass } from "../../shared/buttonClass";
import EmptyState from "../../shared/EmptyState";
import PageHeader from "../../shared/PageHeader";
import { useQueryErrorBoundary } from "../../shared/queryErrorBoundary";
import LoadError from "../../shared/LoadError";
import LoadingLine from "../../shared/LoadingLine";
import { cn } from "@/lib/utils";
import TemplateList from "./TemplateList";
import type { TemplatesFilter, TemplatesLocationState } from "./templatesPageOutlet";
import { templatesByName } from "./templateWorkflow";

const registerLinkClass = cn(buttonClass("primary", "lg"), "pointer-coarse:h-11");

// /templates and every page below it. The list's filter is held here, above
// them, so coming back from a template, by the trail or by Back, finds the
// list filtered as it was left.
export function TemplatesLayout() {
  return <Outlet context={useState("")} />;
}

// /templates: every registered template, one row each, in a table at the
// window's width; a row opens its template's page. The header stands while
// the templates load and when they fail; only the list waits. With none
// registered yet, the page is openplan UI's EmptyState: what to do, or who
// does it.
export default function TemplatesPage() {
  const tenantID = useTenantID();
  const templatesQuery = useTemplatesQuery(tenantID);
  const boundary = useQueryErrorBoundary(templatesQuery.error);
  const [filter, setFilter] = useOutletContext<TemplatesFilter>();
  const deleted = (useLocation().state as TemplatesLocationState | null)?.deletedTemplate ?? null;
  const canPublish = useAuth().me?.global_capabilities.can_manage_templates === true;

  if (templatesQuery.status === "error" && boundary !== null) {
    return <>{boundary}</>;
  }

  return (
    <>
      <PageHeader
        title="Templates"
        action={
          <RequireCapability capability="can_manage_templates">
            <Link to="/templates/new" className={registerLinkClass}>
              <Plus data-icon="inline-start" aria-hidden="true" />
              Register template
            </Link>
          </RequireCapability>
        }
      >
        {deleted !== null && <DeletedNote name={deleted} />}
      </PageHeader>
      {templatesQuery.status === "pending" ? (
        <LoadingLine>Loading templates…</LoadingLine>
      ) : templatesQuery.status === "error" ? (
        <LoadError error={templatesQuery.error} onRetry={() => void templatesQuery.refetch()}>
          Something went wrong while loading templates.
        </LoadError>
      ) : templatesQuery.data.length === 0 ? (
        <div className="rounded-panel border bg-card p-7">
          <EmptyState
            title="No templates yet"
            titleAs="h2"
            description={
              canPublish
                ? "Register a Terraform module from a Git repository to make it available to your stacks."
                : "Templates appear here once someone who can publish registers one."
            }
            action={
              canPublish && (
                <Link to="/templates/new" className={cn(buttonClass("primary"), "pointer-coarse:h-11")}>
                  <Plus data-icon="inline-start" aria-hidden="true" />
                  Register template
                </Link>
              )
            }
          />
        </div>
      ) : (
        // Every registered template, a first sync still running or failed
        // included: it exists from the moment it is registered.
        <TemplateList templates={templatesByName(templatesQuery.data)} filter={filter} onFilterChange={setFilter} />
      )}
    </>
  );
}

// After a delete the page that asked for it is gone and the list is
// showing, so the header says what happened, in a meta line led by
// info, as openplan UI does where a page sends someone on. Focus moves to it:
// the Delete that held focus has gone, and a screen reader hears the line.
// It lasts as long as the history entry: picking a template moves on.
function DeletedNote({ name }: { name: string }) {
  const ref = useRef<HTMLParagraphElement>(null);
  useEffect(() => {
    ref.current?.focus();
  }, []);
  return (
    <p
      ref={ref}
      tabIndex={-1}
      role="status"
      className="flex items-center gap-1.5 text-meta text-muted-foreground outline-none"
    >
      <Info aria-hidden="true" className="size-3.5 shrink-0" />
      <span className="wrap-anywhere">Deleted {name}.</span>
    </p>
  );
}
