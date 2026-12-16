import { GitBranch } from "lucide-react";
import type { TemplateRevision } from "../../api/types";
import Tag from "../../shared/Tag";
import TimeSince from "../../shared/TimeSince";
import { cn } from "@/lib/utils";
import { shortCommitSHA } from "./templateWorkflow";

// One revision as a revision picker lists it: its branch, commit, how long ago and
// whether it is latest, each in a column of fixed width. Branch names differ
// in length, so a joined "branch · commit · date" line leaves every option's
// parts at different places (owner, 2026-11-30); fixed columns line them up.
// A long branch is cut, whole on hover. current marks the revision a
// template runs, where a picker lists it beside the ones it can change to.
export default function RevisionColumns({
  revision,
  latest,
  current = false,
  className
}: {
  revision: TemplateRevision;
  latest: boolean;
  current?: boolean;
  className?: string;
}) {
  return (
    <span className={cn("flex min-w-0 items-center gap-x-4 text-caption text-muted-foreground", className)}>
      <span title={revision.source_ref} className="flex w-46 shrink-0 items-center gap-1 font-mono">
        <GitBranch aria-hidden="true" className="size-3 shrink-0 text-subtle-foreground" />
        <span className="min-w-0 truncate">{revision.source_ref}</span>
      </span>
      <span className="w-16 shrink-0 font-mono">{shortCommitSHA(revision.resolved_commit_sha)}</span>
      {/* Inside the picker's option, so no tab stop of its own. */}
      <span className="w-24 shrink-0 font-sans">
        <TimeSince at={revision.created_at} event="Registered" insideControl />
      </span>
      {latest && <Tag>latest</Tag>}
      {current && <Tag>current</Tag>}
    </span>
  );
}
