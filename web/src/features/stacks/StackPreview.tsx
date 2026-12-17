import { ArrowRight, ArrowUpRight } from "lucide-react";
import { Link } from "react-router-dom";
import { useStackQuery } from "../../api/queries";
import type { AttentionItem, Stack, StackTemplate } from "../../api/types";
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
import DataTable, { metaCellClass as cellClass } from "../../shared/DataTable";
import TimeSince from "../../shared/TimeSince";
import MiddleCut from "../../shared/MiddleCut";
import CopyButton from "../../shared/CopyButton";
import { modulePath, moduleTreeURL } from "../templates/templateLinks";
import { TableCell, TableRow } from "@/components/ui/table";
import { cn } from "@/lib/utils";

// openplan UI's ResourceRow as table cells: template | status | time since.
// Status and time are as wide as their widest real string plus padding
// (measured in Geist at 13px: "waiting for approval" with its icon 142px in
// the middle column's 16; "59 minutes ago" 92px in the last column's 24). The
// template takes the rest, down to the table's measured minimum
// (min-w-preview-table), so nothing scrolls at 1024. There is no action
// column: a status that needs a person is the link to it, so nothing appears
// or moves when a plan starts to wait (#789).
const STATUS_WIDTH = "w-40";
const TIME_WIDTH = "w-29";

// openplan UI's PreviewPanel: the right side of the stacks index, the
// selected stack at a glance, with links into its sections and its own page.
// The header comes from the list row, so it shows at once; the templates wait
// for the stack's own read. A stack a link named beyond the loaded pages has
// no row, so its header waits for that read too.
export default function StackPreview({
  stack,
  attention
}: {
  stack: Stack;
  /** Items keyed by stack template id, for the waiting plans' run links. */
  attention: Map<string, AttentionItem>;
}) {
  const tenantID = useTenantID();
  const stackQuery = useStackQuery(tenantID, stack.id);
  const templates = stackQuery.data?.templates ?? [];
  const base = `/stacks/${stack.id}`;
  const rows = templates.map((stackTemplate) => {
    const item = attention.get(stackTemplate.id);
    return { stackTemplate, label: stackTemplateLabel(stackTemplate, templates), item, runPath: item ? attentionRunPath(item) : null };
  });

  return (
    <div className="flex min-w-0 flex-col">
      {/* The name keeps at least 240px beside the stack's buttons; with less
          (a 1024px window), the buttons go under it instead of squeezing it
          to a letter a line. */}
      <div className="flex flex-wrap items-start justify-between gap-4 border-b border-divider px-7 py-6">
        <div className="flex min-w-0 flex-1 basis-60 flex-col gap-2">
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
          <DataTable columns={[undefined, STATUS_WIDTH, TIME_WIDTH]} className="min-w-preview-table">
            {rows.map(({ stackTemplate, label, item, runPath }) => {
              const event = stackTemplateEvent(stackTemplate, item);
              return (
                <TableRow key={stackTemplate.id} className="group h-13 border-divider hover:bg-transparent">
                  <TableCell className={cellClass}>
                    <Link
                      to={`${base}/templates/${stackTemplate.id}`}
                      className="block truncate font-mono text-meta text-foreground hover:text-primary hover:underline focus-visible:-outline-offset-2"
                      title={label}
                    >
                      {label}
                    </Link>
                    <TemplateSource stackTemplate={stackTemplate} />
                  </TableCell>
                  <TableCell className={cellClass}>
                    {runPath ? (
                      <Link
                        to={runPath}
                        title={`${item?.kind === "waiting_approval" ? "Review plan" : "View run"} #${item?.run?.run_number}`}
                        className="group/status rounded-sm"
                      >
                        {/* The underline goes on the label itself: an inline-flex box
                            takes no decoration from the link around it. */}
                        <StackTemplateStatusLabel
                          stackTemplate={stackTemplate}
                          attention={item}
                          className="underline-offset-3 group-hover/status:underline group-focus-visible/status:underline"
                        />
                      </Link>
                    ) : (
                      <StackTemplateStatusLabel stackTemplate={stackTemplate} attention={item} />
                    )}
                  </TableCell>
                  <TableCell className={cn(cellClass, "text-right text-muted-foreground")}>
                    {event?.at && <TimeSince at={event.at} event={event.verb} />}
                  </TableCell>
                </TableRow>
              );
            })}
          </DataTable>
        )}
      </section>
    </div>
  );
}

// Where a template's module lives, under its name: owner/repo and its folder,
// muted, linking to that folder at the ref the stack runs. It is cut in the
// middle, so the folder, which tells one repository's modules apart, stays
// longest; the whole value is in its title and, on the row's hover or focus,
// a copy button. A template whose revision is gone has no source to show.
function TemplateSource({ stackTemplate }: { stackTemplate: StackTemplate }) {
  if (!stackTemplate.repo_owner || !stackTemplate.repo_name) {
    return null;
  }
  const path = modulePath(stackTemplate.root_path);
  const source = `${stackTemplate.repo_owner}/${stackTemplate.repo_name}${path ? `/${path}` : ""}`;
  return (
    <span className="flex min-w-0 items-center gap-1">
      <a
        href={moduleTreeURL(stackTemplate)}
        target="_blank"
        rel="noreferrer"
        title={source}
        // Named outright: the cut splits the text into boxes that a screen
        // reader would read with stray breaks.
        aria-label={`Repository: ${source}, on GitHub (opens in a new tab)`}
        className="flex min-w-0 items-baseline font-mono text-caption text-muted-foreground hover:text-primary hover:underline"
      >
        <MiddleCut value={source} />
        <ArrowUpRight aria-hidden="true" strokeWidth={2.25} className="relative top-px ml-1 size-3 shrink-0 text-subtle-foreground" />
      </a>
      <CopyButton
        value={source}
        label={path ? "Copy repository and folder" : "Copy repository"}
        className="opacity-0 group-focus-within:opacity-100 group-hover:opacity-100"
      />
    </span>
  );
}
