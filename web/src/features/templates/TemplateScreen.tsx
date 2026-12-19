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
// trail back to the list. The page reads the templates itself, so a link
// straight to it says it is loading rather than that the template is missing;
// the panel then reads its template from that list. Keyed on the template, so
// moving to another (back and forward can) starts its page afresh: open
// steps close, and the list and revisions are read again on mounting, so a
// change made elsewhere shows.
export default function TemplateScreen() {
  const tenantID = useTenantID();
  const { templateId = "" } = useParams<{ templateId: string }>();
  const templatesQuery = useTemplatesQuery(tenantID);
  const boundary = useQueryErrorBoundary(templatesQuery.error);
  if (templatesQuery.status === "error" && boundary !== null) {
    return <>{boundary}</>;
  }
  const template = templatesQuery.data?.find((candidate) => candidate.id === templateId);

  return (
    <TemplatesTrailPage current={template ? templateDisplayName(template) : "Template"}>
      {templatesQuery.status === "pending" ? (
        <LoadingLine className="px-7 py-6">Loading template…</LoadingLine>
      ) : templatesQuery.status === "error" ? (
        <LoadError className="px-7 py-6" error={templatesQuery.error} onRetry={() => void templatesQuery.refetch()}>
          Something went wrong while loading this template.
        </LoadError>
      ) : (
        <TemplatePanel key={templateId} />
      )}
    </TemplatesTrailPage>
  );
}

// /templates/new: Register template as a page of its own, under the same
// trail.
export function RegisterTemplateScreen() {
  return (
    <TemplatesTrailPage current="Register template">
      <RegisterTemplatePanel />
    </TemplatesTrailPage>
  );
}

// A page below /templates: the trail back to the list over the page's card.
function TemplatesTrailPage({ current, children }: { current: string; children: ReactNode }) {
  return (
    <>
      <Breadcrumb crumbs={TRAIL} current={current} className="mb-5" />
      <div className="overflow-clip rounded-panel border bg-card">{children}</div>
    </>
  );
}
