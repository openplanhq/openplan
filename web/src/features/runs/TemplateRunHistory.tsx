import { Link } from "react-router-dom";
import { useTemplateRunsQuery } from "../../api/queries";
import type { TemplateRun } from "../../api/types";
import { useTenantID } from "../../auth/useTenantID";
import PlanDiff from "../../shared/PlanDiff";
import { useQueryErrorBoundary } from "../../shared/queryErrorBoundary";
import EmptyState from "../../shared/EmptyState";
import LoadError from "../../shared/LoadError";
import { stackTemplateRunPath } from "../stacks/templateSelection";
import StatusLabel from "../../shared/StatusLabel";
import TinyTag from "../../shared/TinyTag";
import { runIndicator } from "./runIndicator";
import DataTable, { metaCellClass as cellClass, statusColumnWidth } from "../../shared/DataTable";
import TimeSince from "../../shared/TimeSince";
import { TableCell, TableRow } from "@/components/ui/table";
import { cn } from "@/lib/utils";
import LoadMoreButton from "../../shared/LoadMoreButton";

// Run | Status | Changes | Started | By. Each bounded column is its widest
// real string plus its padding, measured in Geist at 13px: the run "#10420"
// (46.8, mono), a 6px gap and the destroy TinyTag (42.2), in the first
// column's 24; the shared status width; the changes "+128 ~12 −34" (93.6);
// the time "59 minutes ago" (92.3), each in a middle column's 16. The name is
// the one unbounded column, so it goes last: the leftover width falls at the
// row's end, and where the table is cut, the cut lands on the name.
const COLUMNS = ["w-30", statusColumnWidth, "w-28", "w-27.5", undefined];

interface TemplateRunHistoryProps {
  stackId: string;
  stackTemplateId: string;
}

// Every run recorded for a template, newest first, a page at a time with
// Load more under the table: its number (the link to it), where it is, what
// its plan would change, when it started and who started it. There is no
// header row: a run number, a status word, a diff, a time and a name each
// say what they are. Below its minimum the table scrolls, the run held. The
// rows take no actions: a plan is approved or discarded on its run, after
// someone has read it, and a run planning or applying cannot be stopped.
export default function TemplateRunHistory({ stackId, stackTemplateId }: TemplateRunHistoryProps) {
  const tenantID = useTenantID();
  const runsQuery = useTemplateRunsQuery(tenantID, stackTemplateId);
  const runs = runsQuery.data;
  const boundary = useQueryErrorBoundary(runsQuery.error);

  // "No runs yet" before the list arrives would tell someone a template with
  // a history has never run. While it loads this space stays empty (the
  // toolbar's note says the runs are loading to anyone who could start one);
  // if it never arrives, say that, with a retry. A failed poll keeps the runs
  // it had, and they stay on screen.
  if (runs === undefined) {
    if (runsQuery.status !== "error") {
      return null;
    }
    if (boundary !== null) {
      return <>{boundary}</>;
    }
    return (
      <LoadError error={runsQuery.error} onRetry={() => void runsQuery.refetch()}>
        Something went wrong while loading this template's runs.
      </LoadError>
    );
  }

  return (
    <div className="min-w-0">
      {runs.length === 0 ? (
        <EmptyState title="No runs yet" titleAs="h3" description="Plan to see what this template would create." />
      ) : (
        // Run fits "#1042" and its destroy tag (39 + 6 + 42, + 24 of padding);
        // the rest of the table's layout is issue 791's.
        <DataTable columns={COLUMNS} pinFirstColumn label="Runs" className="min-w-runs-table">
          {runs.map((run) => (
            <RunRow key={run.id} run={run} to={stackTemplateRunPath(stackId, stackTemplateId, run.run_number)} />
          ))}
        </DataTable>
      )}
      {runsQuery.hasNextPage && (
        <LoadMoreButton
          className="mt-3"
          noun="runs"
          loading={runsQuery.isFetchingNextPage}
          failed={runsQuery.isFetchNextPageError}
          onClick={() => void runsQuery.fetchNextPage()}
        />
      )}
    </div>
  );
}

function RunRow({ run, to }: { run: TemplateRun; to: string }) {
  return (
    <TableRow className="h-12 border-divider hover:bg-transparent">
      <TableCell className={cellClass}>
        <span className="flex items-center gap-1.5">
          <Link
            to={to}
            className="font-mono text-meta text-foreground hover:text-primary hover:underline focus-visible:-outline-offset-2 pointer-coarse:py-3"
          >
            #{run.run_number}
          </Link>
          {/* A space, so the cell's text is "#2 destroy", not "#2destroy",
              wherever it is read as text; flex lays it out as nothing. */}
          {run.operation === "destroy" && (
            <>
              {" "}
              <TinyTag>destroy</TinyTag>
            </>
          )}
        </span>
      </TableCell>
      <TableCell className={cellClass}>
        <StatusLabel indicator={runIndicator(run)} />
      </TableCell>
      <TableCell className={cellClass}>
        {run.plan_summary && <PlanDiff summary={run.plan_summary} />}
      </TableCell>
      <TableCell className={cn(cellClass, "text-muted-foreground")}>
        <TimeSince at={run.created_at} event="Started" />
      </TableCell>
      <TableCell className={cn(cellClass, "truncate text-muted-foreground")} title={run.trigger_actor_display_name}>
        {run.trigger_actor_display_name}
      </TableCell>
    </TableRow>
  );
}
