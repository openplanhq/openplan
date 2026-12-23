import { useEffect, useRef } from "react";
import { Info } from "lucide-react";
import { useLocation } from "react-router";

/**
 * What a move to a list carries after a delete, so the list can say what
 * happened; the page that asked for it is gone with it. One of the two is set.
 */
export interface DeletedLocationState {
  /** The name of what was deleted. */
  deleted?: string;
  /** The name of what wasn't there to delete, for whichever of two reasons
      the server doesn't tell apart. */
  gone?: string;
}

// After a delete the page that asked for it is gone and the list is
// showing, so the header says what happened, in a meta line led by
// info, as openplan UI does where a page sends someone on. Focus moves to it:
// the Delete that held focus has gone, and a screen reader hears the line.
// It lasts as long as the history entry: moving on drops it.
export default function DeletedNote() {
  const { deleted, gone } = (useLocation().state as DeletedLocationState | null) ?? {};
  const ref = useRef<HTMLParagraphElement>(null);
  useEffect(() => {
    ref.current?.focus();
  }, []);
  if (deleted === undefined && gone === undefined) {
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
      <span className="wrap-anywhere">
        {deleted !== undefined ? `Deleted ${deleted}.` : `${gone} is no longer there for you. It was deleted, or your access to it ended.`}
      </span>
    </p>
  );
}
