import { useId } from "react";
import type { ReactNode } from "react";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { cn } from "@/lib/utils";
import { formatExactTime, formatTimeSince } from "./formatTimestamp";
import { useNow } from "./useNow";

interface TimestampProps {
  /** The instant, as the API sends it (RFC 3339). */
  at: string;
  /** What happened then, as the card's first word: "Applied". */
  event: string;
  /** Set when the time sits inside a link or button: see Timestamp. */
  insideControl?: boolean;
  className?: string;
}

// openplan UI's time: a label, and the exact instant on hover or keyboard
// focus, so every time in the product opens the same card whether its label
// says how long ago or the time itself. The card names the event, so a
// column of bare times still says what each one dates. The label is a
// <time>, so the instant is in the page even unopened.
// Base UI's tooltip ties no description to its trigger and mounts the card
// only while open, so the same words sit hidden beside the label as its
// description: a screen reader hears them on focus without opening anything.
// Inside a link or button the time is no focus stop of its own: one nested in
// a control is invalid HTML and a second stop on the row, and the control's
// name already carries the label. There the card opens on hover only.
export function Timestamp({ at, event, insideControl = false, className, children }: TimestampProps & { children: ReactNode }) {
  const exact = formatExactTime(at);
  const descriptionId = useId();
  return (
    <Tooltip>
      <TooltipTrigger
        aria-describedby={insideControl ? undefined : descriptionId}
        render={
          <time
            dateTime={at}
            tabIndex={insideControl ? undefined : 0}
            className={cn("rounded-sm whitespace-nowrap focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring", className)}
          />
        }
      >
        {children}
      </TooltipTrigger>
      {!insideControl && (
        <span id={descriptionId} hidden>
          {event} {exact.day}, {exact.time}
        </span>
      )}
      <TooltipContent className="flex flex-col gap-0.5">
        <span className="font-medium">
          {event} {exact.day}
        </span>
        <span className="text-background/70 tabular-nums">{exact.time}</span>
      </TooltipContent>
    </Tooltip>
  );
}

// How long ago something happened, moving on with the page's clock.
export default function TimeSince(props: TimestampProps) {
  const now = useNow();
  return <Timestamp {...props}>{formatTimeSince(props.at, now)}</Timestamp>;
}
