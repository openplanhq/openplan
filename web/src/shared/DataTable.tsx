import { useLayoutEffect, useRef, useState, type ReactNode, type RefObject } from "react";
import { Table, TableBody, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { cn } from "@/lib/utils";

// 8px either side of a column boundary makes the 16px between columns, and
// 16px at the row's ends, so a column's width is its content's plus 16px.
export const tableCellClass = "px-2 py-2 first:pl-4 last:pr-4";

// For a table whose cells hold meta-sized text: each cell sets it as its own
// size so all share one baseline; the table's 14px would put a 13px value
// 1px off its neighbours.
export const metaCellClass = cn(tableCellClass, "text-meta");

// A StatusLabel column in the middle of a row: "waiting for approval", the
// widest word of both the run and the stack template vocabularies, is 142px
// with its icon in Geist at 13px, plus 16.
export const statusColumnWidth = "w-40";

// The first cell of every row, held at the left while the frame scrolls, on
// the surface's background so what scrolls passes under it. Once scrolled,
// it casts a shadow on what it covers.
const pinnedClass = cn(
  "[&_tr>:first-child]:sticky [&_tr>:first-child]:left-0 [&_tr>:first-child]:z-1 [&_tr>:first-child]:bg-card",
  "[&_tr>:first-child]:after:pointer-events-none [&_tr>:first-child]:after:absolute [&_tr>:first-child]:after:inset-y-0 [&_tr>:first-child]:after:left-full [&_tr>:first-child]:after:w-4 [&_tr>:first-child]:after:bg-linear-to-r [&_tr>:first-child]:after:from-foreground/8 [&_tr>:first-child]:after:opacity-0",
  "group-data-scrolled/frame:[&_tr>:first-child]:after:opacity-100"
);

// openplan UI's table: fixed columns, so a cell that changes length never
// moves the ones after it, in a bordered frame that scrolls sideways when the
// panel is narrower than the table. The header row, when it has one, names
// each column in caption text, padded as cellClass pads the body's cells.
export default function DataTable({
  columns,
  headings,
  cellClass = tableCellClass,
  className,
  pinFirstColumn = false,
  label,
  children
}: {
  /** Each column's width class; undefined takes the width left over. */
  columns: Array<string | undefined>;
  headings?: string[];
  cellClass?: string;
  /** The table's own classes, such as the width it scrolls below. */
  className?: string;
  /** Holds the first column at the left while the frame scrolls, with a
      shadow on the cut edge while more is to the right and one on the held
      column once scrolled. */
  pinFirstColumn?: boolean;
  /** The frame's name while it scrolls, when it takes a tab stop so the
      keyboard can scroll it. */
  label?: string;
  /** The body's rows. */
  children: ReactNode;
}) {
  const frameRef = useRef<HTMLDivElement>(null);
  const { scrolled, more } = useScrollEdges(frameRef);
  const scrolls = label !== undefined && (scrolled || more);
  return (
    // The cut-edge shadow sits beside the frame, not in it, so it stays put
    // while the table scrolls.
    <div className="relative">
      <div
        ref={frameRef}
        className="group/frame overflow-x-auto rounded-lg border focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
        data-scrolled={scrolled || undefined}
        data-more={more || undefined}
        role={scrolls ? "region" : undefined}
        aria-label={scrolls ? label : undefined}
        tabIndex={scrolls ? 0 : undefined}
      >
        <Table className={cn(pinFirstColumn && pinnedClass, className)}>
          <colgroup>
            {columns.map((width, index) => (
              <col key={index} className={width} />
            ))}
          </colgroup>
          {headings && (
            <TableHeader>
              <TableRow className="border-divider hover:bg-transparent">
                {headings.map((heading) => (
                  <TableHead key={heading} scope="col" className={cn(cellClass, "h-10 text-caption font-medium text-muted-foreground")}>
                    {heading}
                  </TableHead>
                ))}
              </TableRow>
            </TableHeader>
          )}
          <TableBody>{children}</TableBody>
        </Table>
      </div>
      {pinFirstColumn && more && (
        <span aria-hidden="true" className="pointer-events-none absolute inset-y-px right-px w-4 rounded-r-lg bg-linear-to-l from-foreground/8" />
      )}
    </div>
  );
}

// Whether the frame is scrolled from its start, and whether more of the table
// lies past its right edge. Read on scroll and whenever the frame resizes (a
// wider window can make the table fit). Browser zoom leaves scrollLeft a
// fraction off either end, so both allow a pixel.
function useScrollEdges(ref: RefObject<HTMLElement | null>): { scrolled: boolean; more: boolean } {
  const [edges, setEdges] = useState({ scrolled: false, more: false });
  useLayoutEffect(() => {
    const frame = ref.current;
    if (!frame) {
      return;
    }
    const measure = () => {
      const scrolled = frame.scrollLeft >= 1;
      const more = frame.scrollLeft + frame.clientWidth < frame.scrollWidth - 1;
      setEdges((edges) => (edges.scrolled === scrolled && edges.more === more ? edges : { scrolled, more }));
    };
    measure();
    frame.addEventListener("scroll", measure, { passive: true });
    const observer = new ResizeObserver(measure);
    observer.observe(frame);
    return () => {
      frame.removeEventListener("scroll", measure);
      observer.disconnect();
    };
  }, [ref]);
  return edges;
}
