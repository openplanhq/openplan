import { BookMarked, Check, Folder, GitBranch, GitCommitHorizontal, LoaderCircle, Minus, TriangleAlert } from "lucide-react";
import { Link } from "react-router";
import type { Template, TemplateLatestSync } from "../../api/types";
import DataTable, { tableCellClass } from "../../shared/DataTable";
import ExternalLink from "../../shared/ExternalLink";
import MiddleCut from "../../shared/MiddleCut";
import { Highlighted } from "../../shared/SearchPicker";
import SearchField from "../../shared/SearchField";
import StatusLabel from "../../shared/StatusLabel";
import Tag from "../../shared/Tag";
import TimeSince from "../../shared/TimeSince";
import { filterHits } from "../../shared/searchHits";
import { TableCell, TableRow } from "@/components/ui/table";
import { cn } from "@/lib/utils";
import { commitURL, moduleTreeURL, refURL, rootPathOf, templateSource } from "./templateLinks";
import { templatePath } from "./templateRoutes";
import { matchesTemplateFilter, sharedNameTags, shortCommitSHA, templateDisplayName } from "./templateWorkflow";

// Last sync holds a fixed set of strings ("59 minutes ago" and "sync stalled"
// are its widest, about 110px with their icon); Revision a third of the table
// (a branch cut in the middle, a seven-letter commit); Template the rest, as
// the column a person looks a template up by.
const COLUMNS = [undefined, "w-1/3", "w-36"];
const HEADINGS = ["Template", "Revision", "Last sync"];
// Last sync's heading sits over its times, at the row's right edge.
const HEADING_CLASSES = [undefined, undefined, "text-right"];
// A cell's first line is as tall as a name's (26px) whatever it holds, so
// every cell's first and second lines share a baseline across the row.
const cellClass = cn(tableCellClass, "py-2 align-top");
const iconClass = "size-3.5 shrink-0 text-subtle-foreground";
// A value that links out to GitHub: above the row's stretched link, so it
// takes its own clicks and its title shows on hover; a flex box, so a value
// cut in the middle still cuts.
const valueLinkClass = "relative z-1 flex min-w-0 text-meta";

// /templates' list: every template on one row, narrowed by the filter.
// The rows are already in name order. A row says which template it is (its
// name, a tag when another template shares the name, and where its code
// lives), what it follows and the commit it is on, and when it last synced or
// what is wrong with its sync. The name is the row's link, stretched over
// the whole row. Where its code lives, the branch and the commit link out to
// GitHub (#941), without the arrow a link out has elsewhere, since every row
// would repeat it; they sit above the row's link, which the rest of the row
// still is.
export default function TemplateList({ templates, filter, onFilterChange }: { templates: Template[]; filter: string; onFilterChange: (filter: string) => void }) {
  const visible = templates.filter((template) => matchesTemplateFilter(template, filter));
  // Read from every template, not only the visible ones, so a tag doesn't
  // come and go as the filter narrows the list.
  const tags = sharedNameTags(templates);

  return (
    <div className="flex flex-col gap-4">
      <div className="w-90 max-w-full">
        <SearchField label="Filter templates" value={filter} onChange={onFilterChange} />
      </div>
      {visible.length === 0 ? (
        <p className="rounded-lg border bg-card px-4 py-3 text-meta text-muted-foreground">No templates match this filter.</p>
      ) : (
        <DataTable columns={COLUMNS} headings={HEADINGS} headingClasses={HEADING_CLASSES} label="Templates">
          {visible.map((template) => (
            <TemplateRow key={template.id} template={template} tag={tags.get(template.id)} filter={filter} />
          ))}
        </DataTable>
      )}
    </div>
  );
}

function TemplateRow({ template, tag, filter }: { template: Template; tag: string | undefined; filter: string }) {
  const name = templateDisplayName(template);
  const source = templateSource(template);
  // A module at the repository's root is the repository: its book, not a folder.
  const SourceIcon = rootPathOf(template.root_path) === null ? BookMarked : Folder;

  return (
    <TableRow className="relative border-divider hover:bg-primary-tint">
      <TableCell className={cellClass}>
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="flex h-6.5 min-w-0 items-center">
            <Link
              to={templatePath(template.id)}
              className={cn(
                "flex min-w-0 items-center gap-2 text-label text-foreground outline-none",
                "after:absolute after:inset-0 focus-visible:after:outline-2 focus-visible:after:-outline-offset-2 focus-visible:after:outline-ring"
              )}
            >
              <span className="truncate">
                <Highlighted text={name} hits={filterHits(name, filter)} markClassName="font-semibold" />
              </span>
              {/* A space, so the link reads "openplan openplan-lightsail"
                  wherever it is read as text; flex lays it out as nothing. */}
              {tag !== undefined && (
                <>
                  {" "}
                  <Tag>{tag}</Tag>
                </>
              )}
            </Link>
          </span>
          <span className="flex min-w-0 items-center gap-1.5">
            <SourceIcon aria-hidden="true" strokeWidth={2.25} className={iconClass} />
            <ExternalLink
              href={moduleTreeURL(template)}
              site="GitHub"
              term="Path"
              label={source}
              arrow={false}
              className={cn(valueLinkClass, "text-muted-foreground")}
            >
              <MiddleCut value={source} hits={filterHits(source, filter)} />
            </ExternalLink>
          </span>
        </div>
      </TableCell>
      <TableCell className={cellClass}>
        <div className="flex min-w-0 flex-col gap-0.5">
          {/* Centred in the 20px line, 12px mono text sits a pixel above the
              name's 14px baseline; a pixel down puts them on one line
              (measured at 1280). */}
          <span className="flex h-6.5 min-w-0 items-center gap-1.5 pt-px">
            <GitBranch aria-hidden="true" strokeWidth={2.25} className={iconClass} />
            <ExternalLink href={refURL(template)} site="GitHub" term="Ref" label={template.source_ref} arrow={false} className={valueLinkClass}>
              <MiddleCut value={template.source_ref} hits={filterHits(template.source_ref, filter)} />
            </ExternalLink>
          </span>
          {template.latest_commit_sha !== "" && (
            <span className="flex items-center gap-1.5" title={`commit ${template.latest_commit_sha}`}>
              <GitCommitHorizontal aria-hidden="true" strokeWidth={2.25} className={iconClass} />
              <ExternalLink
                href={commitURL({ ...template, resolved_commit_sha: template.latest_commit_sha })}
                site="GitHub"
                term="Commit"
                arrow={false}
                className={cn(valueLinkClass, "text-subtle-foreground")}
              >
                {shortCommitSHA(template.latest_commit_sha)}
              </ExternalLink>
            </span>
          )}
        </div>
      </TableCell>
      <TableCell className={cn(cellClass, "text-right")}>
        {/* Above the row's link, so the time's card opens on hover. */}
        <span className="relative z-1 inline-flex h-6.5 items-center align-top">
          <LastSync template={template} />
        </span>
      </TableCell>
    </TableRow>
  );
}

// When the template last synced, or, in its place, what keeps a person from
// relying on that. A failed or stalled sync waits on a platform engineer and
// says so first. A template no sync has recorded a revision for has nothing
// to install, whatever its first sync is doing, so it says that; a template
// with a revision says when a running sync started, and otherwise when its
// last one finished.
function LastSync({ template }: { template: Template }) {
  const sync = template.latest_sync;
  const trouble = syncTroubleOf(sync);
  if (trouble !== null) {
    return (
      <StatusLabel icon={TriangleAlert} tone="failed" strong>
        {trouble}
      </StatusLabel>
    );
  }
  if (template.latest_template_revision_id === "") {
    return (
      <StatusLabel icon={Minus} tone="idle">
        no revision
      </StatusLabel>
    );
  }
  if (sync?.status === "syncing") {
    return (
      <StatusLabel icon={LoaderCircle} tone="idle">
        syncing
      </StatusLabel>
    );
  }
  if (sync?.completed_at) {
    return (
      <StatusLabel icon={Check} tone="settled">
        <TimeSince at={sync.completed_at} event="Synced" />
      </StatusLabel>
    );
  }
  return null;
}

// The words for a latest sync that waits on a person, or null.
function syncTroubleOf(sync: TemplateLatestSync | null): string | null {
  switch (sync?.status) {
    case "failed":
    case "invalid":
      return "sync failed";
    case "stalled":
      return "sync stalled";
    default:
      return null;
  }
}
