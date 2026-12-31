import { Hourglass, TriangleAlert } from "lucide-react";
import Chip from "../../shared/Chip";
import { troubleMarks } from "./attention";
import type { Trouble } from "./attention";

// The mark at the right of a template's row: one Chip for the worst of what
// needs a person, then how many more things do, so a row keeps its height
// however much is wrong. The rest is spelt out for screen readers and in the
// title; Needs attention lists it too.
export default function AttentionChips({ troubles }: { troubles: Trouble[] }) {
  const marks = troubleMarks(troubles);
  const [worst, ...rest] = marks;
  if (!worst) {
    return null;
  }
  return (
    <span className="flex shrink-0 items-center gap-1.5" title={marks.map((mark) => mark.label).join(", ")}>
      <Chip tone={worst.tone} icon={worst.tone === "destructive" ? TriangleAlert : Hourglass}>
        {worst.label}
      </Chip>
      {rest.length > 0 && (
        <>
          <span aria-hidden="true" className="text-meta font-medium text-muted-foreground">
            +{rest.length}
          </span>
          <span className="sr-only">, {rest.map((mark) => mark.label).join(", ")}</span>
        </>
      )}
    </span>
  );
}
