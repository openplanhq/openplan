import { Check, Hourglass, TriangleAlert } from "lucide-react";
import type { LucideIcon } from "lucide-react";
import { Link } from "react-router";
import { useAttentionQuery } from "../../api/queries";
import type { AttentionItem, AttentionKind } from "../../api/types";
import { useTenantID } from "../../auth/useTenantID";
import TimeSince from "../../shared/TimeSince";
import PageHeader from "../../shared/PageHeader";
import PlanDiff from "../../shared/PlanDiff";
import { useQueryErrorBoundary } from "../../shared/queryErrorBoundary";
import { attentionRunPath, failedOperation, groupAttentionByStack } from "./attention";
import { taggedStackTemplateLabel } from "./stackWorkflow";
import { buttonClass } from "../../shared/buttonClass";
import EmptyState from "../../shared/EmptyState";
import LoadError from "../../shared/LoadError";
import LoadingLine from "../../shared/LoadingLine";
import { cn } from "@/lib/utils";

const trail = [{ label: "Stacks", to: "/stacks" }];

// /stacks/attention: everything that needs a person, on every stack the person
// can view, by kind. The stacks index links here from its summary line.
// Failures come first, then waiting plans; inside a kind, each stack's rows
// sit under its name, worst stack first.
//
// Built to openplan UI: PageHeader with a Breadcrumb trail, a section title
// per kind over a card of stack headings and AttentionRows, and the
// page-level EmptyState.
export default function StackAttentionScreen() {
  const tenantID = useTenantID();
  const { data: items, status, error, refetch } = useAttentionQuery(tenantID);
  const boundary = useQueryErrorBoundary(error);

  if (status === "pending") {
    return (
      <section className="mx-auto max-w-260">
        <LoadingLine>Loading…</LoadingLine>
      </section>
    );
  }

  if (status === "error") {
    if (boundary !== null) {
      return <>{boundary}</>;
    }
    return (
      <LoadError
        as="section"
        className="mx-auto max-w-260 gap-4"
        lead={<PageHeader title="Needs attention" trail={trail} />}
        error={error}
        onRetry={() => void refetch()}
      >
        Something went wrong while loading what needs attention.
      </LoadError>
    );
  }

  return (
    <section className="mx-auto max-w-260">
      <PageHeader title="Needs attention" trail={trail} />
      {items.length === 0 ? (
        <EmptyState
          variant="page"
          icon={Check}
          title="Nothing needs attention"
          titleAs="h2"
          description="Nothing is waiting for approval and nothing has failed."
          action={
            <Link to="/stacks" className={buttonClass("outline")}>
              Back to stacks
            </Link>
          }
        />
      ) : (
        <div className="flex flex-col gap-7">
          {GROUPS.map(({ kind, ...group }) => {
            const inGroup = items.filter((item) => item.kind === kind);
            return inGroup.length > 0 && <AttentionGroup key={group.id} {...group} items={inGroup} />;
          })}
        </div>
      )}
    </section>
  );
}

// Destroy failed leads because every item in it may have left resources
// behind; Plan or apply failed mixes applies, which may have, with plans,
// which changed nothing; a waiting plan has changed nothing yet (owner's
// design, 2026-12-19).
const GROUPS = [
  { id: "failed", kind: "destroy_failed", title: "Destroy failed", icon: TriangleAlert, iconClass: "text-destructive" },
  { id: "run-failed", kind: "run_failed", title: "Plan or apply failed", icon: TriangleAlert, iconClass: "text-destructive" },
  { id: "waiting", kind: "waiting_approval", title: "Waiting for approval", icon: Hourglass, iconClass: "text-warning" }
] as const satisfies readonly { id: string; kind: AttentionKind; title: string; icon: LucideIcon; iconClass: string }[];

// One kind of trouble, its items under each stack's name, worst stack first,
// so a person clears one stack at a time.
function AttentionGroup({
  id,
  icon: Icon,
  iconClass,
  title,
  items
}: {
  id: string;
  icon: LucideIcon;
  iconClass: string;
  title: string;
  items: AttentionItem[];
}) {
  return (
    <section aria-labelledby={`attention-${id}`} className="flex flex-col gap-3">
      <h2 id={`attention-${id}`} className="flex items-center gap-2 text-section-title">
        <Icon aria-hidden="true" className={cn("size-4", iconClass)} />
        {title}
      </h2>
      <div className="divide-y divide-divider overflow-hidden rounded-panel border bg-card">
        {groupAttentionByStack(items).map(({ stack, items: stackItems }) => (
          <div key={stack.id}>
            <h3 className="flex h-9 items-center border-b border-divider bg-canvas px-5 text-meta font-semibold">
              <Link to={`/stacks/${stack.id}`} className="underline-offset-3 hover:underline focus-visible:-outline-offset-2">
                {stack.name}
              </Link>
            </h3>
            <ul className="divide-y divide-divider">
              {stackItems.map((item) => (
                <AttentionRow key={item.stack_template.id} item={item} />
              ))}
            </ul>
          </div>
        ))}
      </div>
    </section>
  );
}

// The row's second line: who planned a waiting plan, or what a failure means
// for what the template manages. A failed plan changed nothing; a failed apply
// may have changed part of what it set out to.
function attentionMeaning(item: AttentionItem): string | null {
  switch (item.kind) {
    case "waiting_approval":
      return item.run && `Planned by ${item.run.trigger_actor_display_name || item.run.trigger_actor}`;
    case "destroy_failed":
      return "The destroy run stopped before it finished. Some resources may still exist.";
    case "run_failed":
      return failedOperation(item) === "apply"
        ? "The apply failed. Some changes may have been made."
        : "The plan failed. Nothing was changed.";
  }
}

// One item: what it is, why it needs a person, when, and the action that
// resolves it.
function AttentionRow({ item }: { item: AttentionItem }) {
  const waiting = item.kind === "waiting_approval";
  const runPath = attentionRunPath(item);
  const templatePath = `/stacks/${item.stack.id}/templates/${item.stack_template.id}`;
  const templateName = taggedStackTemplateLabel(item.stack_template, item.stack_template.shares_name);

  return (
    <li className="flex items-center gap-5 px-5 py-4">
      <div className="flex min-w-0 flex-1 flex-col gap-1">
        {/* Named in full: the stack is the heading above, which a row read
            on its own doesn't carry. */}
        <Link
          to={templatePath}
          aria-label={`${item.stack.name} / ${templateName}`}
          className="w-fit font-mono text-meta text-code-foreground hover:text-primary hover:underline focus-visible:-outline-offset-2"
        >
          {templateName}
        </Link>
        <span className="text-meta text-muted-foreground">{attentionMeaning(item)}</span>
      </div>
      {waiting && <div className="w-37.5 shrink-0">{item.run?.plan_summary && <PlanDiff summary={item.run.plan_summary} />}</div>}
      <div className="w-37.5 shrink-0 text-meta text-muted-foreground">
        {item.at && <TimeSince at={item.at} event={waiting ? "Planned" : "Failed"} />}
      </div>
      <div className="flex w-30 shrink-0 justify-end">
        {runPath && (
          <Link to={runPath} className={buttonClass("outline")}>
            {waiting ? "Review plan" : "View run"}
          </Link>
        )}
      </div>
    </li>
  );
}
