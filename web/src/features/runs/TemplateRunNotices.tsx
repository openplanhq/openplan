import { Hourglass, TriangleAlert } from "lucide-react";
import { Link } from "react-router-dom";
import { useTemplateRunsQuery } from "../../api/queries";
import type { StackTemplate, TemplateRun } from "../../api/types";
import { useTenantID } from "../../auth/useTenantID";
import { buttonClass } from "../../shared/buttonClass";
import PlanDiff from "../../shared/PlanDiff";
import Separator from "../../shared/Separator";
import TimeSince from "../../shared/TimeSince";
import { stackTemplateRunPath } from "../stacks/templateSelection";
import { cn } from "@/lib/utils";

// What on a template waits on a person, above its runs: a plan waiting for
// approval, which Review plan opens, and a destroy that stopped before it
// finished, which View run opens. Nothing when neither is true.
export default function TemplateRunNotices({ stackId, stackTemplate }: { stackId: string; stackTemplate: StackTemplate }) {
  const tenantID = useTenantID();
  const runs = useTemplateRunsQuery(tenantID, stackTemplate.id).data ?? [];
  const waiting = runs.find((run) => run.status === "waiting_approval") ?? null;
  const failed = stackTemplate.lifecycle === "failed";
  const failedRun = failed ? runs.find((run) => run.operation === "destroy" && run.status === "failed") ?? null : null;
  const runPath = (run: TemplateRun) => stackTemplateRunPath(stackId, stackTemplate.id, run.run_number);

  if (!waiting && !failed) {
    return null;
  }

  return (
    <>
      {waiting && (
        <div className="flex items-center gap-6 rounded-lg border px-5 py-4">
          <div className="flex min-w-0 flex-1 flex-col gap-1">
            <span className="flex items-center gap-2 text-label">
              <Hourglass aria-hidden="true" className="size-4 shrink-0 text-warning" />
              {waiting.operation === "destroy" ? "Destroy plan waiting for approval" : "Plan waiting for approval"}
            </span>
            {/* One line whatever the name's length: only the name is cut,
                whole on hover, so no separator is stranded (issue 800). */}
            <span className="flex items-center gap-x-1.5 text-meta whitespace-nowrap text-muted-foreground">
              <span className="shrink-0">Run #{waiting.run_number}</span>
              <Separator />
              <span className="min-w-0 truncate" title={`Planned by ${waiting.trigger_actor_display_name}`}>
                Planned by {waiting.trigger_actor_display_name}
              </span>
              <Separator />
              <TimeSince at={stackTemplate.pending_plan_at || waiting.created_at} event="Planned" className="shrink-0" />
            </span>
          </div>
          {waiting.plan_summary && <PlanDiff summary={waiting.plan_summary} />}
          <Link
            to={runPath(waiting)}
            className={cn(buttonClass("primary"), "shrink-0")}
          >
            Review plan
          </Link>
        </div>
      )}
      {failed && (
        <div className="flex items-center gap-6 rounded-lg border px-5 py-4">
          <div className="flex min-w-0 flex-1 flex-col gap-1">
            <span className="flex items-center gap-2 text-label">
              <TriangleAlert aria-hidden="true" className="size-4 shrink-0 text-destructive" />
              Destroy failed
            </span>
            <span className="text-meta text-muted-foreground">The destroy run stopped before it finished. Some resources may still exist.</span>
          </div>
          {failedRun && (
            <Link
              to={runPath(failedRun)}
              className={cn(buttonClass("outline"), "shrink-0")}
            >
              View run
            </Link>
          )}
        </div>
      )}
    </>
  );
}
