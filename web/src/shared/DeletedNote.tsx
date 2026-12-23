import { useEffect, useRef } from "react";
import { Info } from "lucide-react";
import { useLocation } from "react-router";

/**
 * What a move to a list carries after a delete: the name of what is gone, so
 * the list can say so; the page that asked for it is gone with it.
 */
export interface DeletedLocationState {
  deleted?: string;
}

// After a delete the page that asked for it is gone and the list is
// showing, so the header says what happened, in a meta line led by
// info, as openplan UI does where a page sends someone on. Focus moves to it:
// the Delete that held focus has gone, and a screen reader hears the line.
// It lasts as long as the history entry: moving on drops it.
export default function DeletedNote() {
  const deleted = (useLocation().state as DeletedLocationState | null)?.deleted;
  const ref = useRef<HTMLParagraphElement>(null);
  useEffect(() => {
    ref.current?.focus();
  }, []);
  if (deleted === undefined) {
    return null;
  }
  return (
    <p
      ref={ref}
      tabIndex={-1}
      role="status"
      className="flex items-center gap-1.5 text-meta text-muted-foreground outline-none"
    >
      <Info aria-hidden="true" className="size-3.5 shrink-0" />
      <span className="wrap-anywhere">Deleted {deleted}.</span>
    </p>
  );
}
