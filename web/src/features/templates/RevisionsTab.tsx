import { GitBranch, GitCommitHorizontal } from "lucide-react";
import ExternalLink from "../../shared/ExternalLink";
import { formatTimestamp } from "../../shared/formatTimestamp";
import StatusLabel from "../../shared/StatusLabel";
import Tag from "../../shared/Tag";
import DataTable, { tableCellClass as cellClass } from "../../shared/DataTable";
import { TableCell, TableRow } from "@/components/ui/table";
import { cn } from "@/lib/utils";
import { revisionIndicator } from "./revisionIndicator";
import RevisionSubject from "./RevisionSubject";
import { useTemplate } from "./templateContext";
import { githubLinks } from "./templateLinks";
import { shortCommitSHA } from "./templateWorkflow";

// /templates/:id/revisions: every commit registered, from every branch synced
// into the template (#747), in the API's order, newest first. One line a
// revision, as a deployments list draws it (owner, 2026-11-30): its subject,
// with latest or its state beside it, then its commit, branch and date in
// columns of fixed width. No header row: the icons say what each column is.
// The commit links to GitHub; the branch doesn't, since a feature branch is
// usually deleted once merged.
export default function RevisionsTab() {
  const { revisions, latest } = useTemplate();

  return (
    <section className="flex min-w-0 flex-col gap-3">
      <p className="text-meta text-muted-foreground">
        Every commit registered, newest first. A stack keeps the revision it was added with until someone changes it.
      </p>
      <DataTable columns={[undefined, "w-32", "w-52", "w-28"]} className="min-w-160">
        {revisions.map((templateRevision) => {
          const indicator = revisionIndicator(templateRevision.status);
          return (
            <TableRow key={templateRevision.id} className="h-12 border-divider hover:bg-transparent">
              <TableCell className={cellClass}>
                <span className="flex min-w-0 items-center gap-2">
                  <RevisionSubject subject={templateRevision.commit_subject} />
                  {templateRevision.id === latest.id && (
                    <Tag>
                      latest
                    </Tag>
                  )}
                  {indicator && <StatusLabel indicator={indicator} />}
                </span>
              </TableCell>
              <TableCell className={cellClass}>
                <span className="flex items-center gap-1.5">
                  <GitCommitHorizontal aria-hidden="true" className="size-3.5 shrink-0 text-subtle-foreground" />
                  <ExternalLink href={githubLinks(templateRevision).commit} site="GitHub" term="Commit" className="text-caption">
                    {shortCommitSHA(templateRevision.resolved_commit_sha)}
                  </ExternalLink>
                </span>
              </TableCell>
              <TableCell className={cellClass}>
                <span title={templateRevision.source_ref} className="flex min-w-0 items-center gap-1.5 font-mono text-caption">
                  <GitBranch aria-hidden="true" className="size-3.5 shrink-0 text-subtle-foreground" />
                  <span className="min-w-0 truncate">{templateRevision.source_ref}</span>
                </span>
              </TableCell>
              <TableCell className={cn(cellClass, "text-right text-meta text-muted-foreground")}>
                <time dateTime={templateRevision.created_at} title={templateRevision.created_at}>
                  {formatTimestamp(templateRevision.created_at)}
                </time>
              </TableCell>
            </TableRow>
          );
        })}
      </DataTable>
    </section>
  );
}
