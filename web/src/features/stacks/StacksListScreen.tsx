import { ArrowRight, Hourglass, Layers, Plus, TriangleAlert } from "lucide-react";
import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import type { ReactNode } from "react";
import { Link, useSearchParams } from "react-router";
import { classifyQueryError } from "../../api/problems";
import { useAttentionQuery, useStackQuery, useStacksQuery } from "../../api/queries";
import { queryKeys } from "../../api/queryKeys";
import type { AttentionItem, StackListItem } from "../../api/types";
import { useAuth } from "../../auth/AuthContext";
import RequireCapability from "../../auth/RequireCapability";
import { useTenantID } from "../../auth/useTenantID";
import PageHeader from "../../shared/PageHeader";
import { pluralWord } from "../../shared/plural";
import { useQueryErrorBoundary } from "../../shared/queryErrorBoundary";
import { attentionByStack, attentionByStackTemplate, attentionSummary } from "./attention";
import { stacksPath } from "./templateSelection";
import type { StackAttention } from "./attention";
import AttentionChips from "./AttentionChips";
import NoAccess from "./NoAccess";
import StackPreview from "./StackPreview";
import { buttonClass } from "../../shared/buttonClass";
import { listItemClass } from "../../shared/listItemClass";
import SearchField from "../../shared/SearchField";
import SplitView from "../../shared/SplitView";
import LoadMoreButton from "../../shared/LoadMoreButton";
import { useDebounce } from "../../shared/useDebounce";
import DeletedNote from "../../shared/DeletedNote";
import EmptyState from "../../shared/EmptyState";
import LoadError from "../../shared/LoadError";
import Separator from "../../shared/Separator";
import LoadingLine from "../../shared/LoadingLine";
import { cn } from "@/lib/utils";

// /stacks: every stack the person can view, with the one selected shown beside
// the list, and one line above them when anything, on any stack, needs a
// person. The list is authz-filtered by the backend (AUTH-013), as is the
// attention list; the screen renders what they return and never filters for
// access itself.
//
// The selection lives in the URL (?stack=<id>), so a refresh or a shared link
// keeps it; without one, the first stack is selected. A link to a stack
// beyond the loaded pages reads that stack on its own and previews it with no
// row selected (#404), rather than paging until it turns up.
//
// The list comes a page at a time, newest first, with Load more under it. The
// filter goes to the server as q, so it finds a stack on a page not loaded.
//
// Built to openplan UI: SplitView, its rail the list and its panel the
// selected stack (PreviewPanel, in StackPreview), under PageHeader and
// AttentionSummary; the shared SearchField, ListItem and Chip.

// How long the filter waits for typing to pause before it asks the server.
const FILTER_DEBOUNCE_MS = 250;

export default function StacksListScreen() {
  const tenantID = useTenantID();
  const [filter, setFilter] = useState("");
  const query = useDebounce(filter.trim(), FILTER_DEBOUNCE_MS);
  const stacksQuery = useStacksQuery(tenantID, query);
  const { data: stacks, status, error, refetch } = stacksQuery;
  // The attention list only decorates this page, so while it loads or if it
  // fails the stacks still show, without the summary line and chips.
  const attention = useAttentionQuery(tenantID).data ?? [];
  const boundary = useQueryErrorBoundary(error);
  const { me } = useAuth();
  const canCreateStack = me?.global_capabilities.can_create_stack === true;
  const hasNoRole = me?.global_capabilities.can_read_templates === false;
  const [searchParams] = useSearchParams();
  const linkedID = searchParams.get("stack") ?? "";
  const listed = stacks?.find((stack) => stack.id === linkedID);
  // Under a filter the preview keeps to the list, so it never shows a stack
  // the filter has hidden.
  const readsLinked = linkedID !== "" && stacks !== undefined && listed === undefined && query === "";
  const linkedQuery = useStackQuery(tenantID, readsLinked ? linkedID : "");
  // A stack that isn't there, or that the person may not see, reads as not
  // found everywhere, so a link to one falls back to the first stack. The
  // first answer says so; its retries would only answer the same.
  const linkedAnswer = classifyQueryError(linkedQuery.error ?? linkedQuery.failureReason);
  const showsLinked = readsLinked && linkedAnswer !== 403 && linkedAnswer !== 404;

  // While a new filter loads, the last one's stacks stay on screen, so only an
  // empty answer to no filter at all means there are no stacks for them.
  const noStacks = stacks?.length === 0 && query === "" && !stacksQuery.isPlaceholderData;

  // A tab reads what someone may do once. If their last role has gone since,
  // the empty state would promise them stacks they won't get, so an empty list
  // asks again, once.
  const queryClient = useQueryClient();
  const askedAgain = useRef(false);
  useEffect(() => {
    if (noStacks && !hasNoRole && !askedAgain.current) {
      askedAgain.current = true;
      void queryClient.invalidateQueries({ queryKey: queryKeys.me });
    }
  }, [noStacks, hasNoRole, queryClient]);

  // The header and the rail stand while the stacks load and when they fail, so
  // the page keeps its title, its one action and its frame, and only the list
  // waits.
  const header = () => (
    <PageHeader
      title="Stacks"
      action={
        <RequireCapability capability="can_create_stack">
          {/* A link that looks like the page's primary action. */}
          <Link className={cn(buttonClass("primary", "lg"), "pointer-coarse:h-11")} to="/stacks/new">
            <Plus data-icon="inline-start" aria-hidden="true" />
            Create stack
          </Link>
        </RequireCapability>
      }
    >
      <DeletedNote />
      <AttentionSummary items={attention} />
    </PageHeader>
  );

  if (status === "pending") {
    return <SplitView list={<LoadingLine className="px-5 py-4">Loading stacks…</LoadingLine>} header={header()} />;
  }

  // A page after the first that fails leaves the stacks already shown; only a
  // list with nothing to show is replaced by the error.
  if (status === "error" && stacks === undefined) {
    if (boundary !== null) {
      return <>{boundary}</>;
    }
    // openplan UI's ErrorLine in place of the list, an outline Retry under it.
    return (
      <SplitView
        list={
          <LoadError live className="p-5" error={error} onRetry={() => void refetch()}>
            Something went wrong while loading stacks.
          </LoadError>
        }
        header={header()}
      />
    );
  }

  if (stacks === undefined) {
    return null;
  }
  // With nothing left to show, there is no preview.
  const selected: StackListItem | undefined = showsLinked ? undefined : (listed ?? stacks[0]);
  const byStack = attentionByStack(attention);

  // Both have to hold: an older api, in an upgrade, makes a stack readable
  // before its people's templates are.
  if (noStacks && hasNoRole) {
    return (
      <section>
        {header()}
        <NoAccess me={me} />
      </section>
    );
  }

  // A new install has nothing to list, so its first screen is the page-level
  // empty state alone, with no rail.
  if (noStacks) {
    return (
      <section>
        {header()}
        {/* openplan UI's page-level EmptyState: a card, its one icon plain
            rather than on a tile. It says what a stack is for and offers the
            action that makes one. Someone who may not create one is a
            platform viewer, who sees every stack there is. */}
        <EmptyState
          variant="page"
          icon={Layers}
          title="No stacks yet"
          titleAs="h2"
          description={
            canCreateStack
              ? "Create a stack for each environment you deploy to, such as prod or staging."
              : "Stacks appear here once someone creates one."
          }
          action={
            canCreateStack && (
              <Link to="/stacks/new" className={cn(buttonClass("outline"), "pointer-coarse:h-11")}>
                <Plus data-icon="inline-start" aria-hidden="true" />
                Create stack
              </Link>
            )
          }
        />
      </section>
    );
  }

  return (
    <SplitView
      list={
        <>
          <div className="border-b border-divider p-3">
            <SearchField label="Filter stacks" value={filter} onChange={setFilter} />
          </div>
          <div className="min-h-0 flex-1 overflow-y-auto">
            {stacks.length === 0 ? (
              <p className="px-5 py-4 text-meta text-muted-foreground">No stacks match this filter.</p>
            ) : (
              <ul className="flex flex-col gap-0.5 p-2" aria-label="Stacks">
                {stacks.map((stack) => (
                  <li key={stack.id}>
                    <StackRow stack={stack} selected={stack.id === selected?.id} attention={byStack.get(stack.id)} />
                  </li>
                ))}
              </ul>
            )}
            {stacksQuery.hasNextPage && (
              <LoadMoreButton
                className="px-2 pb-3"
                noun="stacks"
                loading={stacksQuery.isFetchingNextPage}
                failed={stacksQuery.isFetchNextPageError}
                onClick={() => void stacksQuery.fetchNextPage()}
              />
            )}
          </div>
        </>
      }
      header={header()}
    >
      {showsLinked ? (
        <LinkedStackPreview query={linkedQuery} attention={attentionByStackTemplate(attention)} />
      ) : (
        selected && <StackPreview stack={selected} attention={attentionByStackTemplate(attention)} />
      )}
    </SplitView>
  );
}

// The preview of a stack a link named beyond the loaded pages: its own read
// stands in for the list row the header comes from.
function LinkedStackPreview({ query, attention }: { query: ReturnType<typeof useStackQuery>; attention: Map<string, AttentionItem> }): ReactNode {
  if (query.data) {
    return <StackPreview stack={query.data.stack} attention={attention} />;
  }
  if (query.status === "error") {
    return (
      <LoadError live className="px-7 py-6" error={query.error} onRetry={() => void query.refetch()}>
        Something went wrong while loading this stack.
      </LoadError>
    );
  }
  return <LoadingLine className="px-7 py-6">Loading stack…</LoadingLine>;
}

// One line under the title that says what needs a person, linking to the page
// that lists it: red when anything failed, amber when everything only waits.
// Nothing at all when nothing needs a person.
function AttentionSummary({ items }: { items: AttentionItem[] }) {
  const summary = attentionSummary(items);
  if (!summary) {
    return null;
  }
  const Icon = summary.failed ? TriangleAlert : Hourglass;
  const tone = summary.failed ? "text-destructive" : "text-warning";
  return (
    <Link
      to="/stacks/attention"
      data-tone={summary.failed ? "failed" : "attention"}
      className="group inline-flex min-h-7 w-fit flex-wrap items-center gap-x-2 text-body text-muted-foreground"
    >
      <Icon aria-hidden="true" className={cn("size-4 shrink-0", tone)} />
      <span className={cn("font-medium underline-offset-3 group-hover:underline", tone)}>{summary.lead}</span>
      <Separator />
      <span className="flex items-center gap-2">
        {summary.breakdown}
        <ArrowRight
          aria-hidden="true"
          className="size-4 shrink-0 text-subtle-foreground transition-transform group-hover:translate-x-0.5 motion-reduce:transition-none"
        />
      </span>
    </Link>
  );
}

// A stack in the list. Choosing it changes the preview, not the page, so it
// replaces the history entry rather than adding one.
function StackRow({ stack, selected, attention }: { stack: StackListItem; selected: boolean; attention: StackAttention | undefined }) {
  return (
    <Link
      to={stacksPath(stack.id)}
      replace
      aria-current={selected ? "true" : undefined}
      className={listItemClass(selected)}
    >
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="flex min-w-0 items-baseline gap-2">
          {/* The name never shrinks: it is only capped, short of the line
              when a slug follows, so the slug is what gets cut. */}
          <span
            className={cn(
              "shrink-0 truncate text-label",
              stack.slug_is_derived ? "max-w-full" : "max-w-beside-slug",
              selected && "text-primary-strong"
            )}
            title={stack.name}
          >
            {stack.name}
          </span>
          {/* A slug the name already gives would only repeat it. */}
          {!stack.slug_is_derived && (
            <span className="min-w-0 truncate font-mono text-meta text-muted-foreground" title={stack.slug}>
              {stack.slug}
            </span>
          )}
        </span>
        <TemplateCount templates={stack.template_count} selected={selected} />
      </span>
      {attention && <AttentionChips attention={attention} />}
    </Link>
  );
}

// A list row's second line: how many templates the stack holds, the number set
// apart. An empty stack reads quieter, in subtle grey, except on the selected
// row, where subtle grey on primary-soft would fall under 4.5:1.
function TemplateCount({ templates, selected }: { templates: number; selected: boolean }) {
  const empty = templates === 0;
  return (
    <span
      className={cn("flex items-center gap-1.25 text-meta", empty && !selected ? "text-subtle-foreground" : "text-muted-foreground")}
    >
      <Layers aria-hidden="true" className="size-3 shrink-0" strokeWidth={2.25} />
      {empty ? (
        "No templates"
      ) : (
        <span>
          <span className="font-medium text-foreground">{templates}</span> {pluralWord(templates, "template", "templates")}
        </span>
      )}
    </span>
  );
}
