import { useId, useState } from "react";
import type { ReactNode } from "react";
import { ChevronRight, TriangleAlert } from "lucide-react";
import { buttonClass } from "./buttonClass";
import { cn } from "@/lib/utils";

// openplan UI's ErrorPanel: a failure that needs more than one line, such as a
// sync or a registration that the server refused. It is drawn as a Notice is,
// a bordered block of its own, so it can never be read as part of the text
// beside it: a headline after a destructive triangle, then what to do next,
// then the server's own words. Those sit straight inside the one border, in
// mono under the headline: a second box inside the first read as clutter
// (owner, 2026-10-21).
//
// A failure whose cause the server names, such as a sync's error_code, is
// said in words: the cause as the headline, the next step under it, and the
// details behind "Show details" (detailsCollapsed). Any other gets a generic
// headline with the raw text as details, shown open, since nothing else says
// what went wrong.
//
// It is announced (role="alert") when it appears, as anything that just
// happened is; live={false} leaves out the announcement for a record, such as
// a run's failure, as ErrorLine does. A record that heads a page's section
// makes its title a heading (titleAs), so heading navigation reaches it.
// Show details is described by the title, so it says whose details it opens.
export default function ErrorPanel({
  title,
  titleAs: Title = "p",
  children,
  output,
  details,
  detailsCollapsed = false,
  live = true,
}: {
  /** What failed, in a few words: "Sync failed". */
  title: ReactNode;
  /** The title's element: a heading where the panel heads a section. */
  titleAs?: "h4" | "p";
  /** The next step, in one or two sentences, or a list of them. */
  children?: ReactNode;
  /**
   * What the thing that failed printed, shown open above the details: a
   * failed run's command error, with the workflow's wrapper as its details.
   */
  output?: string;
  /** The server's own words, as written. */
  details?: string;
  /** Hide the details behind "Show details" until asked for. */
  detailsCollapsed?: boolean;
  /** Announce it when it appears; false for a record. */
  live?: boolean;
}) {
  const [open, setOpen] = useState(!detailsCollapsed);
  const titleId = useId();
  const detailsId = useId();
  const hasDetails = details !== undefined && details.trim() !== "";

  return (
    <div role={live ? "alert" : undefined} className="flex min-w-0 items-start gap-3 rounded-lg border px-5 py-4">
      <TriangleAlert aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-destructive" />
      <div className="flex min-w-0 flex-1 flex-col gap-1">
        <Title id={titleId} className="text-label text-foreground">
          {title}
        </Title>
        {children !== undefined && <div className="text-meta text-muted-foreground">{children}</div>}
        {output !== undefined && output.trim() !== "" && (
          <pre className="m-0 mt-1 font-mono text-log whitespace-pre-wrap text-code-foreground wrap-anywhere">{output}</pre>
        )}
        {hasDetails && detailsCollapsed && (
          <button
            type="button"
            className={cn(buttonClass("quiet"), "mt-1 self-start")}
            aria-expanded={open}
            aria-controls={detailsId}
            aria-describedby={titleId}
            onClick={() => setOpen((value) => !value)}
          >
            <ChevronRight data-icon="inline-start" aria-hidden="true" className={cn("size-3.5 transition-transform", open && "rotate-90")} />
            {open ? "Hide details" : "Show details"}
          </button>
        )}
        {hasDetails && open && (
          <pre
            id={detailsId}
            className="m-0 mt-1 font-mono text-log whitespace-pre-wrap text-code-foreground wrap-anywhere"
          >
            {details}
          </pre>
        )}
      </div>
    </div>
  );
}
