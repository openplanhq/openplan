import { Hourglass, TriangleAlert } from "lucide-react";
import Chip from "../../shared/Chip";
import { attentionMarks } from "./attention";
import type { StackAttention } from "./attention";

// The mark at the right of a list row: one Chip for the worst of what needs
// a person, then how many more things do, so a row keeps its height however
// much is wrong. The rest is spelt out for screen readers and in the title;
// the preview and Needs attention list it too. On a template's row (single)
// a waiting plan's Chip gives no count: a template has at most one.
export default function AttentionChips({ attention, single = false }: { attention: StackAttention; single?: boolean }) {
  const marks = attentionMarks(attention, single);
  const [worst, ...rest] = marks;
  if (!worst) {
    return null;
  }
  const more = rest.reduce((sum, mark) => sum + mark.count, 0);
  return (
    <span className="flex shrink-0 items-center gap-1.5" title={marks.map((mark) => mark.label).join(", ")}>
      <Chip tone={worst.tone} icon={worst.tone === "destructive" ? TriangleAlert : Hourglass}>
        {worst.label}
      </Chip>
      {more > 0 && (
        <>
          <span aria-hidden="true" className="text-caption font-medium text-muted-foreground">
            +{more}
          </span>
          <span className="sr-only">, {rest.map((mark) => mark.label).join(", ")}</span>
        </>
      )}
    </span>
  );
}
