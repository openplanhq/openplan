import { ArrowRight, ArrowUpRight, BookMarked } from "lucide-react";
import { Link } from "react-router-dom";
import { useStackQuery } from "../../api/queries";
import type { AttentionItem, StackListItem, StackTemplate } from "../../api/types";
import RequireCapability from "../../auth/RequireCapability";
import { useTenantID } from "../../auth/useTenantID";
import { attentionRunPath } from "./attention";
import NoTemplatesState from "./NoTemplatesState";
import StackMeta from "./StackMeta";
import StackTemplateStatusLabel, { stackTemplateEvent } from "./StackTemplateStatusLabel";
import StackSectionLinks, { stackHeaderLinkClass } from "./StackSectionLinks";
import { stackTemplateLabel } from "./stackWorkflow";
import RequestIdNote from "../../shared/RequestIdNote";
import LoadingLine from "../../shared/LoadingLine";
import DataTable, { tableCellClass } from "../../shared/DataTable";
import TimeSince from "../../shared/TimeSince";
import { modulePath, moduleTreeURL } from "../templates/templateLinks";
import { TableCell, TableRow } from "@/components/ui/table";
import { cn } from "@/lib/utils";

// openplan UI's ResourceRow as table cells: name | repository | status | time
// since | action. Name and repository share what's left; status, time and
// action are as wide as their widest real string plus the table's 16px
// (measured in Geist at 13px: "waiting for approval" with its icon 142px,
// "59 minutes ago" 92px, "Review plan" 74px). The action column is there only
// when a row has an action, so a stack with nothing to review ends at its
// time. Every cell holds meta-sized text and sets it as its own size, so all
// share one baseline; the table's 14px would put the status and the action
// 1px below the name.
const cellClass = cn(tableCellClass, "text-meta");
const STATUS_WIDTH = "w-40";
const TIME_WIDTH = "w-28";
const ACTION_WIDTH = "w-24";

// openplan UI's PreviewPanel: the right side of the stacks index, the
// selected stack at a glance, with links into its sections and its own page.
// The header comes from the list row, so it shows at once; the templates wait
// for the stack's own read.
export default function StackPreview({
  stack,
  attention
}: {
  stack: StackListItem;
  /** Items keyed by stack template id, for the waiting plans' run links. */
  attention: Map<string, AttentionItem>;
}) {
  const tenantID = useTenantID();
  const stackQuery = useStackQuery(tenantID, stack.id);
  const templates = stackQuery.data?.templates ?? [];
  const base = `/stacks/${stack.id}`;
  const rows = templates.map((stackTemplate) => {
    const item = attention.get(stackTemplate.id);
    return { stackTemplate, item, runPath: item ? attentionRunPath(item) : null };
  });
  const hasAction = rows.some((row) => row.runPath !== null);

  return (
    <div className="flex min-w-0 flex-col">
      <div className="flex flex-col gap-4 border-b border-divider px-7 py-6 sm:flex-row sm:items-start sm:justify-between">
        <div className="flex min-w-0 flex-col gap-2">
          <h2 className="font-heading text-title wrap-anywhere">{stack.name}</h2>
          <StackMeta stack={stack} />
        </div>
        <StackSectionLinks stackId={stack.id}>
          <Link to={base} className={stackHeaderLinkClass}>
            Open stack
            <ArrowRight data-icon="inline-end" aria-hidden="true" />
          </Link>
        </StackSectionLinks>
      </div>

      <section aria-labelledby="stack-preview-templates" className="flex flex-col gap-3 px-7 pt-5 pb-7">
        <div className="flex items-center justify-between gap-3">
          <h3 id="stack-preview-templates" className="text-section-title">
            Templates
          </h3>
          <RequireCapability capability="can_operate" stackId={stack.id}>
            <Link to={`${base}/templates/new`} className="text-meta font-medium text-primary hover:underline">
              Add template
            </Link>
          </RequireCapability>
        </div>
        {stackQuery.status === "pending" ? (
          <LoadingLine>Loading templates…</LoadingLine>
        ) : stackQuery.status === "error" ? (
          <div className="flex flex-col gap-1">
            <p className="text-meta text-muted-foreground">
              Something went wrong while loading this stack's templates.
            </p>
            <RequestIdNote error={stackQuery.error} />
          </div>
        ) : templates.length === 0 ? (
          <NoTemplatesState stackId={stack.id} heading="h4" />
        ) : (
          <DataTable
            columns={[undefined, undefined, STATUS_WIDTH, TIME_WIDTH, ...(hasAction ? [ACTION_WIDTH] : [])]}
            className="min-w-2xl"
          >
            {rows.map(({ stackTemplate, item, runPath }) => {
              const event = stackTemplateEvent(stackTemplate, item);
              return (
                <TableRow key={stackTemplate.id} className="h-13 border-divider hover:bg-transparent">
                  <TableCell className={cellClass}>
                    <Link
                      to={`${base}/templates/${stackTemplate.id}`}
                      className="block truncate font-mono text-meta text-foreground hover:text-primary hover:underline focus-visible:-outline-offset-2"
                      title={stackTemplateLabel(stackTemplate)}
                    >
                      {stackTemplateLabel(stackTemplate)}
                    </Link>
                  </TableCell>
                  <TableCell className={cellClass}>
                    <ModuleLink stackTemplate={stackTemplate} />
                  </TableCell>
                  <TableCell className={cellClass}>
                    <StackTemplateStatusLabel stackTemplate={stackTemplate} attention={item} />
                  </TableCell>
                  <TableCell className={cn(cellClass, "text-right text-muted-foreground")}>
                    {event?.at && <TimeSince at={event.at} event={event.verb} />}
                  </TableCell>
                  {hasAction && (
                    <TableCell className={cn(cellClass, "text-right")}>
                      {runPath && (
                        <Link to={runPath} className="text-meta font-medium text-primary hover:underline">
                          {item?.kind === "waiting_approval" ? "Review plan" : "View run"}
                        </Link>
                      )}
                    </TableCell>
                  )}
                </TableRow>
              );
            })}
          </DataTable>
        )}
      </section>
    </div>
  );
}

// Where a template's module lives: the book icon, as the Templates page marks
// a repository (its word in a tooltip and, for a screen reader, in the link),
// then owner/repo over the folder, muted, as the Templates list stacks a name
// over its source. Both link to that folder at the ref the stack runs. The two
// short lines fit the row's height, so every row stays one row tall; each is
// cut on its own where ExternalLink would wrap, with the whole value in the
// title. A template whose revision is gone has no repository, so no link.
function ModuleLink({ stackTemplate }: { stackTemplate: StackTemplate }) {
  if (!stackTemplate.repo_owner || !stackTemplate.repo_name) {
    return null;
  }
  const repository = `${stackTemplate.repo_owner}/${stackTemplate.repo_name}`;
  const path = modulePath(stackTemplate.root_path);
  return (
    <span className="flex min-w-0 items-start gap-1.5">
      <span title="Repository" className="mt-0.5 flex shrink-0 text-subtle-foreground">
        <BookMarked aria-hidden="true" className="size-3.5" />
      </span>
      <a
        href={moduleTreeURL(stackTemplate)}
        target="_blank"
        rel="noreferrer"
        title={path ? `${repository}/${path}` : repository}
        className="group flex min-w-0 flex-col font-mono whitespace-nowrap text-foreground hover:text-primary"
      >
        <span className="flex min-w-0 items-baseline text-meta">
          <span className="sr-only">Repository: </span>
          <span className="truncate group-hover:underline">{repository}</span>
          <ArrowUpRight aria-hidden="true" strokeWidth={2.25} className="relative top-px ml-1 size-3 shrink-0 text-subtle-foreground" />
        </span>
        {path && (
          <span className="truncate text-caption text-muted-foreground group-hover:underline">
            <span className="sr-only">/</span>
            {path}
          </span>
        )}
        <span className="sr-only">, on GitHub (opens in a new tab)</span>
      </a>
    </span>
  );
}
