import { CircleArrowUp } from "lucide-react";
import { Link } from "react-router";
import { useTemplateQuery, useTemplateRevisionsQuery } from "../../api/queries";
import type { StackTemplate } from "../../api/types";
import { useTenantID } from "../../auth/useTenantID";
import Separator from "../../shared/Separator";
import StatusLabel from "../../shared/StatusLabel";
import { revisionLockReason, useLockState } from "../runs/lockReasons";
import { defaultRevision, latestContains, sameTemplate } from "../templates/templateWorkflow";
import { stackTemplatePath } from "./templateSelection";

// Says, after the ref in the panel's header, that the template has a newer
// revision than the one installed. Stacks never move on their own, so it leads
// to Change revision, which opens on that revision; while the revision can't
// be changed it is the same words without the link, and Settings says why.
//
// Only when the template is different there: a commit can change nothing in it,
// or undo what an earlier one changed (#1043). And only when the latest's
// branch contains what the stack runs: following it from an unmerged branch
// would drop what only that branch has, which Change revision says to whoever
// goes there (#975, #978). Until both reads arrive, or if one fails, it says
// nothing: the panel works without it.
export default function UpdateNotice({ stackId, stackTemplate }: { stackId: string; stackTemplate: StackTemplate }) {
  const tenantID = useTenantID();
  const template = useTemplateQuery(tenantID, stackTemplate.template_id).data;
  const revisions = useTemplateRevisionsQuery(tenantID, stackTemplate.template_id).data;
  const locked = revisionLockReason(useLockState(stackId, stackTemplate)) !== "";

  if (!template || !revisions) {
    return null;
  }
  const latest = defaultRevision(template, revisions);
  // An installed revision missing from the ones read was synced after them, so
  // the latest they name is older: someone else moved the stack meanwhile.
  const installed = revisions.find((revision) => revision.id === stackTemplate.desired_template_revision_id);
  if (!latest || !installed || latest.id === installed.id || sameTemplate(latest, installed) || !latestContains(template, installed)) {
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
