import type { ReactNode } from "react";
import { useParams } from "react-router";
import { useTemplatesQuery } from "../../api/queries";
import { useTenantID } from "../../auth/useTenantID";
import Breadcrumb from "../../shared/Breadcrumb";
import LoadError from "../../shared/LoadError";
import LoadingLine from "../../shared/LoadingLine";
import { useQueryErrorBoundary } from "../../shared/queryErrorBoundary";
import RegisterTemplatePanel from "./RegisterTemplatePanel";
import TemplatePanel from "./TemplatePanel";
import { templateDisplayName } from "./templateWorkflow";

const TRAIL = [{ label: "Templates", to: "/templates" }];

// /templates/:templateId/*: one template, as a page of its own under the
// trail back to the list. The panel reads its template from the list, so the
// page waits for the list: a link straight to it says it is loading rather
// than that the template is missing. Keyed on the template, so moving to
// another (back and forward can) starts its page afresh: open steps close,
// and the list and revisions are read again on mounting, so a change made
// elsewhere shows.
export default function TemplateScreen() {
  const { templateId = "" } = useParams<{ templateId: string }>();
  const template = useTemplatesQuery(useTenantID()).data?.find((candidate) => candidate.id === templateId);

  return (
    <TemplatesTrailPage
      current={template ? templateDisplayName(template) : "Template"}
      loading="Loading template…"
      failed="Something went wrong while loading this template."
    >
      <TemplatePanel key={templateId} />
    </TemplatesTrailPage>
  );
}

// /templates/new: Register template as a page of its own, under the same
// trail. It opens the new template once the list holds it, so a list that
// can't be read says so here rather than leave the form registering on.
export function RegisterTemplateScreen() {
  return (
    <TemplatesTrailPage current="Register template" failed="Something went wrong while loading templates.">
      <RegisterTemplatePanel />
    </TemplatesTrailPage>
  );
}

// A page below /templates: the trail back to the list over the page's card,
// whose contents give way to the list's error, with Retry, and, for a page
// that waits for the list, to a loading line.
function TemplatesTrailPage({ current, loading, failed, children }: { current: string; loading?: string; failed: string; children: ReactNode }) {
  const templatesQuery = useTemplatesQuery(useTenantID());
  const boundary = useQueryErrorBoundary(templatesQuery.error);
  if (templatesQuery.status === "error" && boundary !== null) {
    return <>{boundary}</>;
  }

  return (
    <>
      <Breadcrumb crumbs={TRAIL} current={current} className="mb-5" />
      <div className="overflow-clip rounded-panel border bg-card">
        {templatesQuery.status === "error" ? (
          <LoadError className="px-7 py-6" error={templatesQuery.error} onRetry={() => void templatesQuery.refetch()}>
            {failed}
          </LoadError>
        ) : templatesQuery.status === "pending" && loading !== undefined ? (
          <LoadingLine className="px-7 py-6">{loading}</LoadingLine>
        ) : (
          children
        )}
      </div>
    </>
  );
}
