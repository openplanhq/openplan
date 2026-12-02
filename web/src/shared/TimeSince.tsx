import { useId } from "react";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { cn } from "@/lib/utils";
import { formatExactTime, formatTimeSince } from "./formatTimestamp";
import { useNow } from "./useNow";

// openplan UI's TimeSince: how long ago something happened, moving on with
// the page's clock, and the exact instant on hover or keyboard focus. The
// card names the event, so a column of bare times still says what each one
// dates. The label is a <time>, so the instant is in the page even unopened.
// Base UI's tooltip ties no description to its trigger and mounts the card
// only while open, so the same words sit hidden beside the label as its
// description: a screen reader hears them on focus without opening anything.
export default function TimeSince({
  at,
  event,
  className
}: {
  /** The instant, as the API sends it (RFC 3339). */
  at: string;
  /** What happened then, as the card's first word: "Applied". */
  event: string;
  className?: string;
}) {
  const now = useNow();
  const exact = formatExactTime(at);
  const descriptionId = useId();
  return (
    <Tooltip>
      <TooltipTrigger
        aria-describedby={descriptionId}
        render={
          <time
            dateTime={at}
            tabIndex={0}
            className={cn("rounded-sm whitespace-nowrap focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring", className)}
          />
        }
      >
        {formatTimeSince(at, now)}
      </TooltipTrigger>
      <span id={descriptionId} hidden>
        {event} {exact.day}, {exact.time}
      </span>
      <TooltipContent className="flex flex-col gap-0.5">
        <span className="font-medium">
          {event} {exact.day}
        </span>
        <span className="text-background/70 tabular-nums">{exact.time}</span>
      </TooltipContent>
    </Tooltip>
  );
}
