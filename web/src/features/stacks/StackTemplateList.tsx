import { ArrowLeft, Plus } from "lucide-react";
import { useState } from "react";
import type { ReactNode } from "react";
import { Link, useLocation } from "react-router";
import type { AttentionItem, StackTemplate } from "../../api/types";
import RequireCapability from "../../auth/RequireCapability";
import { listItemClass } from "../../shared/listItemClass";
import SearchField from "../../shared/SearchField";
import StatusLabel from "../../shared/StatusLabel";
import TimeSince from "../../shared/TimeSince";
import { cn } from "@/lib/utils";
import { failedOperation } from "./attention";
import type { Trouble } from "./attention";
import AttentionChips from "./AttentionChips";
import { goingIndicator, isWaiting, stackTemplateEvent } from "./StackTemplateStatusLabel";
import { stackTemplatePath, templateTabOf } from "./templateSelection";
import { stackTemplateLabel } from "./stackWorkflow";

// The stack page's rail: under its filter, the way back to the stacks, then
// the stack's templates in the API's order, narrowed as the person types, each
// a link to the same tab of that template. Add template ends the list for
// people who may add one. The rows scroll; the filter and the way back stay.
//
// The way back lands on the stacks, searched as the person left them. It takes
// the breadcrumb's place (#806), as Cloudflare's dashboard leads back from a
// domain to the domains.
//
// Rows push a history entry: a selection here is a working page, so the
// browser's Back returns to the template before.
export default function StackTemplateList({
  stackId,
  templates,
  selectedId,
  adding,
  attention
}: {
  stackId: string;
  templates: StackTemplate[];
  /** The template the panel shows, if any. */
  selectedId: string | null;
  /** On templates/new, where Add template is the current row. */
  adding: boolean;
  /** Each template's attention item, which dates a failed destroy. */
  attention: Map<string, AttentionItem>;
}) {
  const [filter, setFilter] = useState("");
  const tab = templateTabOf(useLocation().pathname);
  const query = filter.trim().toLowerCase();
  const labelled = templates.map((stackTemplate) => ({ stackTemplate, label: stackTemplateLabel(stackTemplate, templates) }));
  const visible = query === "" ? labelled : labelled.filter(({ label }) => label.toLowerCase().includes(query));

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="border-b border-divider p-3">
        <SearchField label="Filter templates" value={filter} onChange={setFilter} />
      </div>
      <div className="px-2 pt-2">
        <Link
          to="/stacks"
          className="flex h-9 items-center gap-2 rounded-lg px-2.5 text-label text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:-outline-offset-2"
        >
          <ArrowLeft aria-hidden="true" className="size-4 shrink-0" />
          Back to stacks
        </Link>
        <div aria-hidden="true" className="mx-0.5 mt-1 h-px bg-divider" />
      </div>
      <div className="flex min-h-0 flex-1 flex-col gap-0.5 overflow-y-auto p-2">
        {templates.length === 0 ? (
          <p className="p-3 text-meta text-muted-foreground">
            No templates in this stack yet.
          </p>
        ) : visible.length === 0 ? (
          <p className="p-3 text-meta text-muted-foreground">
            No templates match this filter.
          </p>
        ) : (
          <ul className="flex flex-col gap-0.5" aria-label="Templates">
            {visible.map(({ stackTemplate, label }) => (
              <li key={stackTemplate.id}>
                <StackTemplateRow
                  stackTemplate={stackTemplate}
                  label={label}
                  to={stackTemplatePath(stackId, stackTemplate.id, tab)}
                  selected={!adding && stackTemplate.id === selectedId}
                  attention={attention.get(stackTemplate.id)}
                />
              </li>
            ))}
          </ul>
        )}
        <RequireCapability capability="can_operate" stackId={stackId}>
          <Link
            to={`/stacks/${stackId}/templates/new`}
            aria-current={adding ? "true" : undefined}
            className={cn(listItemClass(adding), "min-h-11 justify-start gap-2 text-label", adding ? "text-primary-strong" : "text-primary")}
          >
            <Plus aria-hidden="true" className="size-4 shrink-0" />
            {adding ? "New template" : "Add template"}
          </Link>
        </RequireCapability>
      </div>
    </div>
  );
}

// One template: its name, then its ref and what last happened, and a chip
// only when something on it needs a person.
function StackTemplateRow({
  stackTemplate,
  label,
  to,
  selected,
  attention
}: {
  stackTemplate: StackTemplate;
  /** Its label, tagged where another of the stack's installs shares it. */
  label: string;
  to: string;
  selected: boolean;
  attention: AttentionItem | undefined;
}) {
  const activity = templateActivity(stackTemplate, attention);
  // A failed destroy can stand behind the plan to destroy it again.
  const troubles: Trouble[] = [];
  if (stackTemplate.lifecycle === "failed") troubles.push("destroyFailed");
  if (isWaiting(stackTemplate)) troubles.push("waiting");
  if (attention?.kind === "run_failed") troubles.push(failedOperation(attention) === "apply" ? "applyFailed" : "planFailed");

  return (
    <Link to={to} aria-current={selected ? "true" : undefined} className={listItemClass(selected)}>
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className={cn("truncate font-mono text-meta font-medium", selected && "text-primary-strong")} title={label}>
          {label}
        </span>
        {/* What last happened sits at the row's right edge, so every row's
            time ends in one column whatever its branch's length. A branch
            can be a long ref: it gives way, cut with its full text in a
            title, so the time (a failed destroy's, say) stays readable and
            nothing runs under the chips. */}
        <span className="flex min-w-0 items-center gap-3 text-meta text-muted-foreground">
          <span className="min-w-0 truncate font-mono" title={stackTemplate.source_ref}>
            {stackTemplate.source_ref}
          </span>
          {activity && <span className="ml-auto shrink-0">{activity}</span>}
        </span>
      </span>
      <AttentionChips troubles={troubles} />
    </Link>
  );
}

// What is happening to the template, as its row says it: what a run is doing,
// and otherwise what last happened. That is a waiting plan, a failed run or the
// last apply with how long ago, the verb alone when its time is not on record,
// or Never applied.
// The row is a link, so the time is no tab stop of its own; the link's name
// carries it. The panel header says none of this: the status beside it and
// the runs below already do (#778).
function templateActivity(stackTemplate: StackTemplate, attention: AttentionItem | undefined): ReactNode | null {
  const going = goingIndicator(stackTemplate);
  if (going) {
    return <StatusLabel indicator={going} />;
  }
  const event = stackTemplateEvent(stackTemplate, attention);
  if (event === null) {
    const failed = stackTemplate.lifecycle === "failed" || attention?.kind === "run_failed";
    return !failed && stackTemplate.live_state === "never" ? "Never applied" : null;
  }
  if (!event.at) {
    return event.verb;
  }
  return (
    <>
      {event.verb} <TimeSince at={event.at} event={event.verb} insideControl />
    </>
  );
}
