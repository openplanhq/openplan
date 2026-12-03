import { LoaderCircle } from "lucide-react";
import type { LucideIcon } from "lucide-react";
import type { ComponentProps } from "react";
import { cn } from "@/lib/utils";

// What a state asks of a person, which is what its colour says. A settled state
// stays grey so the ones that need someone are what draws the eye. success is
// for an installed template that is applied: the owner chose to let a stack's
// healthy rows read as healthy at a glance (#777), in a green dark enough
// that the attention and failed tones still lead.
export type StatusLabelTone = "settled" | "success" | "idle" | "attention" | "failed";

/** A state as a StatusLabel draws it: its word, its icon, its tone, and
    whether it needs a person now. */
export interface StatusIndicator {
  label: string;
  icon: LucideIcon;
  tone: StatusLabelTone;
  strong: boolean;
}

const TONE_CLASSES: Record<StatusLabelTone, string> = {
  settled: "text-muted-foreground",
  success: "text-success",
  idle: "text-subtle-foreground",
  attention: "text-warning",
  failed: "text-destructive"
};

// Either the parts, or an indicator that holds them, as the features' mappers
// (runIndicator, revisionIndicator) return.
type StatusLabelProps = ComponentProps<"span"> &
  (
    | {
        icon: LucideIcon;
        tone: StatusLabelTone;
        /** Medium weight, for a state that needs a person now. */
        strong?: boolean;
        indicator?: never;
      }
    | { indicator: StatusIndicator; icon?: never; tone?: never; strong?: never }
  );

// A state as an icon and a word, with no pill and no fill: openplan UI's
// StatusLabel. The word carries the meaning, so the icon is decorative, and
// colour is never the only signal.
//
// The words sit on the baseline and the icon is centred on them. With the
// whole label centred instead, its baseline would be the icon's bottom edge,
// and in a line of text, such as a table cell, the words would ride 2px
// above their neighbours.
export default function StatusLabel({
  indicator,
  icon: Icon = indicator!.icon,
  tone = indicator!.tone,
  strong = indicator?.strong ?? false,
  children = indicator?.label,
  className,
  ...props
}: StatusLabelProps) {
  return (
    <span
      data-tone={tone}
      className={cn("inline-flex items-baseline gap-1.75 text-meta whitespace-nowrap", TONE_CLASSES[tone], strong && "font-medium", className)}
      {...props}
    >
      {/* The one icon that moves: loader-circle marks a state still at work
          (planning, applying, validating), and standing still it reads as
          stuck. Reduced motion stops it, as it stops every animation. */}
      <Icon aria-hidden="true" className={cn("size-3.5 shrink-0 self-center", Icon === LoaderCircle && "animate-spin")} strokeWidth={2.25} />
      {children}
    </span>
  );
}
