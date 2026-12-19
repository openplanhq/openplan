import { Link, useParams } from "react-router";
import { useTemplatesQuery } from "../../api/queries";
import { useTenantID } from "../../auth/useTenantID";
import { buttonClass } from "../../shared/buttonClass";
import LoadError from "../../shared/LoadError";
import PageHeader from "../../shared/PageHeader";
import { useQueryErrorBoundary } from "../../shared/queryErrorBoundary";
import { cn } from "@/lib/utils";
import RegisterTemplatePanel from "./RegisterTemplatePanel";
import TemplatePanel from "./TemplatePanel";
import { templatesTrail } from "./templateRoutes";

// /templates/:templateId/*: one template's page. Keyed on the template, so
// moving to another (back and forward can) starts its page afresh: open
// steps close, a sync never follows the person, and the list and revisions
// are read again on mounting, so a change made elsewhere shows.
export default function TemplateScreen() {
  const { templateId = "" } = useParams<{ templateId: string }>();
  return <TemplatePanel key={templateId} />;
}

// /templates/new: Register template as a page of its own, its header (name,
// the trail back and Cancel) over the form's card. It opens the new template
// once the list holds it, so a list that can't be read says so, with Retry,
// in place of the form rather than leave it registering on.
export function RegisterTemplateScreen() {
  const templatesQuery = useTemplatesQuery(useTenantID());
  const boundary = useQueryErrorBoundary(templatesQuery.error);
  if (templatesQuery.status === "error" && boundary !== null) {
    return <>{boundary}</>;
  }

  return (
    <>
      <PageHeader
        title="Register template"
        trail={templatesTrail}
        action={
          <Link to="/templates" className={cn(buttonClass("outline", "lg"), "pointer-coarse:h-11")}>
            Cancel
          </Link>
        }
      >
        <p className="text-meta text-muted-foreground">from a Git repository</p>
      </PageHeader>
      <div className="overflow-clip rounded-panel border bg-card">
        {templatesQuery.status === "error" ? (
          <LoadError className="px-7 py-6" error={templatesQuery.error} onRetry={() => void templatesQuery.refetch()}>
            Something went wrong while loading templates.
          </LoadError>
        ) : (
          <RegisterTemplatePanel />
        )}
      </div>
    </>
  );
}
