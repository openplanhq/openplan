import { Cloud, KeyRound, Users } from "lucide-react";
import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import RequireCapability from "../../auth/RequireCapability";
import { buttonClass } from "../../shared/buttonClass";
import { cn } from "@/lib/utils";

/** A stack header's buttons: its section links and the preview's Open stack. */
export const stackHeaderLinkClass = cn(buttonClass("outline", "lg"), "pointer-coarse:h-11");

// A stack's sections, in the stack page's header and in the stacks index's
// preview, so the preview and the page it leads to agree. Environment and
// Access are for the people who manage its access; Cloud credentials is for
// everyone who can view the stack, who read how it signs in to AWS there.
// What follows them (the preview's Open stack) shares their row. The row
// holds its buttons: a long stack name wraps instead.
export default function StackSectionLinks({ stackId, children }: { stackId: string; children?: ReactNode }) {
  const gate = (content: ReactNode) => <RequireCapability capability="can_manage_access" stackId={stackId}>{content}</RequireCapability>;
  return (
    <div className="flex shrink-0 flex-wrap items-center gap-2">
      {gate(
        <Link to={`/stacks/${stackId}/environment`} className={stackHeaderLinkClass}>
          <KeyRound data-icon="inline-start" aria-hidden="true" />
          Environment
        </Link>
      )}
      <Link to={`/stacks/${stackId}/cloud-credentials`} className={stackHeaderLinkClass}>
        <Cloud data-icon="inline-start" aria-hidden="true" />
        Cloud credentials
      </Link>
      {gate(
        <Link to={`/stacks/${stackId}/access`} className={stackHeaderLinkClass}>
          <Users data-icon="inline-start" aria-hidden="true" />
          Access
        </Link>
      )}
      {children}
    </div>
  );
}
