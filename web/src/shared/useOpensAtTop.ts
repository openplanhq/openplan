import { useLayoutEffect } from "react";
import { useNavigationType } from "react-router";

/**
 * Opens a page at its top, for a page reached from one that is scrolled down:
 * the window keeps its place from one to the next otherwise. The browser's own
 * Back and Forward keep theirs, and so does moving about within the page.
 * page is which one it is, when one component draws several.
 */
export function useOpensAtTop(page = "") {
  const arrivedBy = useNavigationType();
  // Only opening the page counts, not how a later move within it was made.
  useLayoutEffect(() => {
    if (arrivedBy !== "POP") {
      window.scrollTo(0, 0);
    }
  }, [page]);
}
