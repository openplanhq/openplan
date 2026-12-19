import type { ReactNode } from "react";
import { ArrowUpRight } from "lucide-react";
import { cn } from "@/lib/utils";
import { Breakable, piecesAfter } from "./breakAfter";

// A link out of openplan, as openplan UI draws one: the value it names in the
// foreground, a small arrow, and words for a screen reader saying where it
// goes and that it opens a new tab. Machine values (a repository, a commit)
// are mono; words are not.
//
// A long value wraps only after a "/" or "-", so a line never ends inside a
// name, and is never cut: the whole value is what someone copies or checks.
// Its last piece is glued to the arrow, so the arrow never starts a line on
// its own. Only a single piece wider than the column breaks where it must.
// A value already laid out (a path cut in the middle) is drawn as given.
//
// In a dense list, where an arrow on every value would be noise, it can go
// without its arrow (owner, #941): the value alone, which takes the link
// look on hover, and the same words for a screen reader.
export default function ExternalLink({
  href,
  site,
  term,
  mono = true,
  arrow = true,
  className,
  children
}: {
  href: string;
  /** Where the link goes, as a person names it: "GitHub". */
  site: string;
  /** What the value is, for a screen reader, when an icon says it on screen. */
  term?: string;
  mono?: boolean;
  arrow?: boolean;
  /** Overrides the meta size where the line around it is set smaller. */
  className?: string;
  children: ReactNode;
}) {
  const icon = arrow && <ArrowUpRight aria-hidden="true" strokeWidth={2.25} className="relative top-px ml-1 inline size-3 text-subtle-foreground" />;
  const pieces = typeof children === "string" ? piecesAfter(children, "/-") : [];
  const last = pieces.pop();
  return (
    <a
      href={href}
      target="_blank"
      rel="noreferrer"
      className={cn("min-w-0 text-meta text-foreground wrap-anywhere hover:text-primary hover:underline", mono && "font-mono", className)}
    >
      {term && <span className="sr-only">{term}: </span>}
      {typeof children === "string" ? (
        <>
          <Breakable pieces={pieces} />
          {pieces.length > 0 && <wbr />}
          <span className="whitespace-nowrap">
            {last}
            {icon}
          </span>
        </>
      ) : (
        <>
          {children}
          {icon}
        </>
      )}
      <span className="sr-only">, on {site} (opens in a new tab)</span>
    </a>
  );
}
