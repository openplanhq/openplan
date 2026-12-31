import { ArrowRight, Hourglass, Layers, Plus, TriangleAlert } from "lucide-react";
import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import type { ReactNode } from "react";
import { Link } from "react-router";
import { useAnyStackQuery, useAttentionQuery, useStacksQuery } from "../../api/queries";
import { queryKeys } from "../../api/queryKeys";
import type { AttentionItem } from "../../api/types";
import { useAuth } from "../../auth/AuthContext";
import RequireCapability from "../../auth/RequireCapability";
import { useTenantID } from "../../auth/useTenantID";
import { buttonClass } from "../../shared/buttonClass";
import DeletedNote from "../../shared/DeletedNote";
import EmptyState from "../../shared/EmptyState";
import LoadError from "../../shared/LoadError";
import LoadingLine from "../../shared/LoadingLine";
import LoadMoreButton from "../../shared/LoadMoreButton";
import PageHeader from "../../shared/PageHeader";
import { useQueryErrorBoundary } from "../../shared/queryErrorBoundary";
import SearchField from "../../shared/SearchField";
import Separator from "../../shared/Separator";
import { useDebounce } from "../../shared/useDebounce";
import { cn } from "@/lib/utils";
import { attentionSummary } from "./attention";
import NoAccess from "./NoAccess";
import StackList from "./StackList";
import { useStacksSearch } from "./StacksLayout";

// How long the search waits for typing to pause before it asks the server.
const SEARCH_DEBOUNCE_MS = 250;

// /stacks: every stack the person can view, a row each, those that are running
// first and then the last active, and one line above them when anything, on
// any stack, needs a person. The list is authz-filtered by the backend
// (AUTH-013), as is the attention list; the screen renders what they return
// and never filters for access itself.
//
// The search goes to the server, so it finds a stack on a page not loaded.
// What is typed is held by StacksLayout, so it is there on coming back. Two
// things follow, and most of what is below is about them. The answer on screen
// can be for another search than the one in the box, so nothing is said about
// a search until its own answer is here. And a search that finds nothing can't
// tell "nothing matches" from "no stacks at all", so then the page asks that
// too.
export default function StacksListScreen() {
  const tenantID = useTenantID();
  const [search, setSearch] = useStacksSearch();
  const typed = search.trim();
  const asked = useDebounce(typed, SEARCH_DEBOUNCE_MS);
  const stacksQuery = useStacksQuery(tenantID, asked);
  const { data: stacks, error, refetch } = stacksQuery;
  const foundNothing = stacks?.length === 0 && !stacksQuery.isPlaceholderData;
  const anyStackQuery = useAnyStackQuery(tenantID, foundNothing && asked !== "");
  const noStacks = foundNothing && (asked === "" || (anyStackQuery.isFetchedAfterMount && anyStackQuery.data === false));
  const hasStacks = stacks !== undefined && stacks.length > 0;

  // The attention list only adds its line, so while it loads or if it fails
  // the stacks still show.
  const attention = useAttentionQuery(tenantID).data ?? [];
  const boundary = useQueryErrorBoundary(error);
  const { me } = useAuth();
  const canCreateStack = me?.global_capabilities.can_create_stack === true;
  const hasNoRole = me?.global_capabilities.can_read_templates === false;

  // A tab reads what someone may do once, and both of these say it has changed
  // since: their last role may have gone, or they have been given their first.
  const roleNews = noStacks ? "none left" : hasStacks && hasNoRole ? "a first one" : null;
  const queryClient = useQueryClient();
  useEffect(() => {
    if (roleNews !== null) {
      void queryClient.invalidateQueries({ queryKey: queryKeys.me });
    }
  }, [roleNews, queryClient]);

  // Once someone has searched, the box stays whatever the answer is: it is
  // where they change what they typed, and it has their focus.
  const [hasSearched, setHasSearched] = useState(search !== "");
  const showsSearch = hasStacks || (hasSearched && !(noStacks && search === ""));

  if (!hasSearched && stacks === undefined && boundary !== null) {
    return <>{boundary}</>;
  }

  // The header stands while the stacks load and when they fail, so the page
  // keeps its title and its one action, and only the list waits.
  return (
    <section>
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
      {/* The list brings itself up to date while someone reads it. When a row on
          screen moves to the top, the browser's scroll anchoring would follow it
          and throw the window up there too, so there is none here. That takes in
          Load more: held in place alone, it would push the window past the
          stacks it brings. */}
      <div className="flex flex-col gap-4 [overflow-anchor:none]">
        {showsSearch && (
          <div className="w-90 max-w-full">
            <SearchField
              label="Search stacks"
              value={search}
              onChange={(value) => {
                setHasSearched(true);
                setSearch(value);
              }}
            />
          </div>
        )}
        {results()}
      </div>
    </section>
  );

  function results(): ReactNode {
    // Both have to hold: an older api, in an upgrade, makes a stack readable
    // before its people's templates are.
    if (noStacks && hasNoRole) {
      return <NoAccess me={me} />;
    }
    if (noStacks) {
      return <NoStacks canCreateStack={canCreateStack} />;
    }
    // A page after the first that fails leaves the stacks already shown; only
    // a list with nothing to show is replaced by the error.
    if (stacksQuery.isError && stacks === undefined) {
      return <StacksLoadError error={error} onRetry={() => void refetch()} />;
    }
    if (foundNothing && anyStackQuery.isError && anyStackQuery.data === undefined) {
      return <StacksLoadError error={anyStackQuery.error} onRetry={() => void anyStackQuery.refetch()} />;
    }
    if (hasStacks) {
      return (
        <>
          <StackList stacks={stacks} search={asked} />
          {stacksQuery.hasNextPage && (
            <LoadMoreButton
              noun="stacks"
              loading={stacksQuery.isFetchingNextPage}
              failed={stacksQuery.isFetchNextPageError}
              onClick={() => void stacksQuery.fetchNextPage()}
            />
          )}
        </>
      );
    }
    if (foundNothing && typed === asked && anyStackQuery.isFetchedAfterMount) {
      // A status, as "Searching…" is, so a screen reader hears how it ended.
      return (
        <p role="status" className="rounded-lg border bg-card px-4 py-3 text-meta text-muted-foreground">
          No stacks match.
        </p>
      );
    }
    return <LoadingLine>{typed === "" ? "Loading stacks…" : "Searching…"}</LoadingLine>;
  }
}

// openplan UI's ErrorLine in place of the list, an outline Retry under it.
function StacksLoadError({ error, onRetry }: { error: unknown; onRetry: () => void }) {
  return (
    <LoadError live error={error} onRetry={onRetry}>
      Something went wrong while loading stacks.
    </LoadError>
  );
}

// A new install has nothing to list. openplan UI's page-level EmptyState: a
// card, its one icon plain rather than on a tile. It says what a stack is for
// and offers the action that makes one. Someone who may not create one is a
// platform viewer, who sees every stack there is.
function NoStacks({ canCreateStack }: { canCreateStack: boolean }) {
  return (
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
  );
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
