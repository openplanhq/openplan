import { CircleArrowUp } from "lucide-react";
import { Link } from "react-router";
import { useTemplateQuery, useTemplateRevisionsQuery } from "../../api/queries";
import type { StackTemplate } from "../../api/types";
import { useTenantID } from "../../auth/useTenantID";
import Separator from "../../shared/Separator";
import StatusLabel from "../../shared/StatusLabel";
import { revisionLockReason, useLockState } from "../runs/lockReasons";
import { defaultRevision } from "../templates/templateWorkflow";
import { stackTemplatePath } from "./templateSelection";

// Says, after the ref in the panel's header, that the template has a newer
// revision than the one installed. Stacks never move on their own, so it leads
// to Change revision, which opens on that revision; while the revision can't
// be changed it is the same words without the link, and Settings says why.
//
// Only for an install from the template's own branch: following it from
// another would drop what only that branch has (#975). Until both reads
// arrive, or if one fails, it says nothing: the panel works without it.
export default function UpdateNotice({ stackId, stackTemplate }: { stackId: string; stackTemplate: StackTemplate }) {
  const tenantID = useTenantID();
  const template = useTemplateQuery(tenantID, stackTemplate.template_id).data;
  const revisions = useTemplateRevisionsQuery(tenantID, stackTemplate.template_id).data;
  const locked = revisionLockReason(useLockState(stackId, stackTemplate)) !== "";

  if (!template || !revisions || stackTemplate.source_ref !== template.source_ref) {
    return null;
  }
  const latest = defaultRevision(template, revisions);
  // An installed revision missing from the ones read was synced after them, so
  // the latest they name is older: someone else moved the stack meanwhile.
  const known = revisions.some((revision) => revision.id === stackTemplate.desired_template_revision_id);
  if (!latest || !known || latest.id === stackTemplate.desired_template_revision_id) {
    return null;
  }

  return (
    <>
      <Separator />
      {locked ? (
        <StatusLabel icon={CircleArrowUp} tone="settled">
          update available
        </StatusLabel>
      ) : (
        <Link
          to={stackTemplatePath(stackId, stackTemplate.id, "change-revision")}
          className="group/update rounded-sm"
        >
          {/* The underline goes on the label itself: an inline-flex box
              takes no decoration from the link around it. */}
          <StatusLabel
            icon={CircleArrowUp}
            tone="settled"
            strong
            className="text-primary underline-offset-3 group-hover/update:underline group-focus-visible/update:underline"
          >
            update available
          </StatusLabel>
        </Link>
      )}
    </>
  );
}
