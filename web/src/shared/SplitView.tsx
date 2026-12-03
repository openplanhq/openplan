import type { ReactNode } from "react";

// openplan UI's SplitView: a page's list in a rail down the window's left edge,
// and beside it the page's header over its panel. The rail sits beside the
// header, not under it, so nothing the header holds (the attention line, a
// stack's tags, the note after a delete) can move it: from the stacks to a
// stack, or over to Templates, the list keeps its place (#806).
//
// The rail stays in view under the top bar while the page scrolls, and is
// exactly as tall as the window below it: each list keeps its filter (and a
// stack's way back) at the top and scrolls its rows beneath. Its negative
// margin undoes the p-8 the shell gives a canvas page, so the rail sits flush
// with the window's edge; anything else such a page renders instead (an error,
// Page not found, the first-run empty state) keeps the padding.
export default function SplitView({ list, header, children }: { list: ReactNode; header?: ReactNode; children?: ReactNode }) {
  return (
    <div className="-m-8 flex">
      <div className="sticky top-top-bar flex h-below-top-bar w-90 shrink-0 flex-col border-r bg-card">{list}</div>
      <div className="min-w-0 flex-1 p-8">
        {header}
        {children && <div className="overflow-clip rounded-panel border bg-card">{children}</div>}
      </div>
    </div>
  );
}
