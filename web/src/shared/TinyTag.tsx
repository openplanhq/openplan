import type { ReactNode } from "react";

// openplan UI's TinyTag: a warning the size of a footnote, set beside a name
// that must stay the row's first read (a destroy run's number). Red, because
// what it marks takes things away. Its one use so far is "destroy", so it is
// not a variant of Tag, which is grey, mono and never coloured by its value.
export default function TinyTag({ children }: { children: ReactNode }) {
  return (
    <span className="inline-flex shrink-0 items-center rounded-xs bg-destructive-soft px-1 text-tiny text-destructive inset-ring inset-ring-destructive/18">
      {children}
    </span>
  );
}
