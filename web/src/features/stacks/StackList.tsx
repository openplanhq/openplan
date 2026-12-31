import type { ReactNode } from "react";
import { Link } from "react-router";
import type { StackActivity, StackListItem } from "../../api/types";
import AppliedIcon from "../../shared/AppliedIcon";
import { pluralCount } from "../../shared/plural";
import { Highlighted } from "../../shared/SearchPicker";
import { searchHits, tagHits } from "../../shared/searchHits";
import Tag from "../../shared/Tag";
import TimeSince, { Timestamp } from "../../shared/TimeSince";
import { cn } from "@/lib/utils";

/**
 * /stacks' list: a stack to a row, in the order the server gives. A row says
 * which stack it is (its name, a slug someone chose, its tags) and, at the
 * right of the name, how many of its templates are applied and what last
 * happened on it. What needs a person is the line above the list's to say.
 *
 * The rows share the list's columns, so the icons, the numbers, the dots and
 * the times each start at one place down the list. The name is the row's link,
 * stretched over the whole row. search is what the list was searched by, whose
 * words are marked wherever a row shows them.
 *
 * The list brings itself up to date while someone reads it. When a row on screen
 * moves to the top, the browser's scroll anchoring would follow it and throw the
 * window up there too, so the list has none.
 */
export default function StackList({ stacks, search }: { stacks: StackListItem[]; search: string }) {
  return (
    <ul aria-label="Stacks" className="grid [overflow-anchor:none] grid-cols-stacks divide-y divide-divider overflow-hidden rounded-lg border bg-card">
      {stacks.map((stack) => (
        <StackRow key={stack.id} stack={stack} search={search} />
      ))}
    </ul>
  );
}

function StackRow({ stack, search }: { stack: StackListItem; search: string }) {
  const tags = Object.entries(stack.tags);
  return (
    <li className="relative col-span-full grid grid-cols-subgrid gap-y-0.5 px-4 py-2 transition-colors hover:bg-primary-tint">
      <span className="flex h-6.5 min-w-0 items-baseline gap-2">
        {/* The name never shrinks: it is only capped, short of the line when a
            slug follows, so the slug is what gets cut. */}
        <Link
          to={`/stacks/${stack.id}`}
          title={stack.name}
          className={cn(
            "shrink-0 truncate text-label text-foreground outline-none",
            stack.slug_is_derived ? "max-w-full" : "max-w-beside-slug",
            "after:absolute after:inset-0 focus-visible:after:outline-2 focus-visible:after:-outline-offset-2 focus-visible:after:outline-ring"
          )}
        >
          <Highlighted text={stack.name} hits={searchHits(stack.name, search)} markClassName="font-semibold" />
        </Link>
        {/* A slug the name already gives would only repeat it. */}
        {!stack.slug_is_derived && (
          <span className="min-w-0 truncate font-mono text-meta text-muted-foreground" title={stack.slug}>
            <Highlighted text={stack.slug} hits={searchHits(stack.slug, search)} markClassName="font-medium" />
          </span>
        )}
      </span>
      {/* An api from before the upgrade says neither of these. */}
      {stack.applied_template_count !== undefined && <AppliedTemplates count={stack.applied_template_count} />}
      {stack.activity !== undefined && <LastActivity activity={stack.activity} />}
      {tags.length > 0 && (
        <span className="col-span-full flex min-w-0 flex-wrap items-center gap-2">
          {tags.map(([key, value]) => (
            <Tag key={key}>
              <span className="overflow-hidden text-ellipsis whitespace-pre">
                <Highlighted text={`${key}: ${value}`} hits={tagHits(key, value, search)} markClassName="font-medium" />
              </span>
            </Tag>
          ))}
        </span>
      )}
    </li>
  );
}

// 13px text centred in the name's 26px line sits a pixel above the name's
// baseline; a pixel down puts them on one line.
const factClass = "flex h-6.5 items-center pt-px text-meta whitespace-nowrap text-muted-foreground";
// Above the row's link, so what it opens on hover opens. Only the words
// themselves: around them the row is the link.
const hoverClass = "relative z-1";

// The number alone, as GitHub shows a repository's stars: what it counts is
// its title, and what a screen reader hears.
function AppliedTemplates({ count }: { count: number }) {
  const words = `${pluralCount(count, "template", "templates")} applied`;
  return (
    <span className={cn(factClass, "col-start-2 pl-4")}>
      <span title={words} className={cn(hoverClass, "flex items-center gap-1.5 tabular-nums")}>
        <AppliedIcon aria-hidden="true" className="size-4 shrink-0" />
        <span aria-hidden="true">{count}</span>
        <span className="sr-only">{words}</span>
      </span>
    </span>
  );
}

function LastActivity({ activity }: { activity: StackActivity }) {
  return (
    <>
      {/* Between two facts, but bigger than Separator's, which is lost beside
          an icon. */}
      <span aria-hidden="true" className="col-start-3 mx-2 mt-0.5 flex h-6.5 items-center">
        <span className="size-0.75 rounded-full bg-separator" />
      </span>
      <span className={cn(factClass, "col-start-4")}>
        <span>{activityWords(activity)}</span>
      </span>
    </>
  );
}

function activityWords({ kind, at }: StackActivity): ReactNode {
  switch (kind) {
    case "running":
      return "Running now";
    case "ran":
      return (
        <>
          Ran <TimeSince at={at} event="Ran" className={hoverClass} />
        </>
      );
    case "changed":
      return (
        <>
          Changed <TimeSince at={at} event="Changed" className={hoverClass} />
        </>
      );
    case "created":
      return (
        <Timestamp at={at} event="Created" className={hoverClass}>
          Never ran
        </Timestamp>
      );
  }
}
