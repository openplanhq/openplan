import { useEffect, useRef } from "react";
import { Info, Plus } from "lucide-react";
import { Link, Outlet, useLocation, useMatch } from "react-router-dom";
import { useTemplatesQuery } from "../../api/queries";
import RequireCapability from "../../auth/RequireCapability";
import { useTenantID } from "../../auth/useTenantID";
import { buttonClass } from "../../shared/buttonClass";
import PageHeader from "../../shared/PageHeader";
import SplitView from "../../shared/SplitView";
import { useQueryErrorBoundary } from "../../shared/queryErrorBoundary";
import LoadError from "../../shared/LoadError";
import LoadingLine from "../../shared/LoadingLine";
import { cn } from "@/lib/utils";
import TemplateList from "./TemplateList";
import type { IndexOutletContext } from "../../shared/indexOutlet";
import type { TemplatesLocationState } from "./templatesPageOutlet";
import { templatesByName } from "./templateWorkflow";

const registerLinkClass = cn(buttonClass("primary", "lg"), "pointer-coarse:h-11");

// /templates: every registered template in the rail, by name; beside it the
// page's header over the selected template's panel, which is the route below
// rendered into <Outlet />. With no template in the URL, the index draws the
// first one without changing the URL. The header and the rail stand while the
// templates load and when they fail; only the list waits.
export default function TemplatesPage() {
  const tenantID = useTenantID();
  const templatesQuery = useTemplatesQuery(tenantID);
  const boundary = useQueryErrorBoundary(templatesQuery.error);
  const templateMatch = useMatch("/templates/:templateId/*");
  const deleted = (useLocation().state as TemplatesLocationState | null)?.deletedTemplate ?? null;

  const header = (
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
  );

  if (templatesQuery.status === "pending") {
    return <SplitView list={<LoadingLine className="px-5 py-4">Loading templates…</LoadingLine>} header={header} />;
  }

  if (templatesQuery.status === "error") {
    if (boundary !== null) {
      return <>{boundary}</>;
    }
    return (
      <SplitView
        list={
          <LoadError className="p-5" error={templatesQuery.error} onRetry={() => void templatesQuery.refetch()}>
            Something went wrong while loading templates.
          </LoadError>
        }
        header={header}
      />
    );
  }

  // Every registered template, a first sync still running or failed
  // included: it exists from the moment it is registered.
  const templates = templatesByName(templatesQuery.data);
  const first = templates[0] ?? null;
  const onPanel = templateMatch !== null;
  const registering = templateMatch?.params.templateId === "new";
  const selectedId = onPanel ? (registering ? null : templateMatch.params.templateId ?? null) : first?.id ?? null;
  const outletContext: IndexOutletContext = { indexTemplateId: first?.id ?? null };

  return (
    <SplitView list={<TemplateList templates={templates} selectedId={selectedId} />} header={header}>
      <Outlet context={outletContext} />
    </SplitView>
  );
}

// After a delete the panel that asked for it is gone and the first template
// left is showing, so the header says what happened, in a meta line led by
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
