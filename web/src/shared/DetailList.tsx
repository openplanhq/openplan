import { useId } from "react";
import type { ReactNode } from "react";
import { cn } from "@/lib/utils";

/**
 * The facts of one record, as openplan UI's DetailList draws them: terms over
 * values in a bordered grid. Three equal columns by default (a run's facts);
 * one column where a value runs past a third of the frame, such as a
 * workload identity subject.
 */
export function DetailList({ columns = 3, children }: { columns?: 1 | 3; children: ReactNode }) {
  return (
    <dl className={cn("grid min-w-0 gap-x-6 gap-y-4 rounded-lg border px-5 py-4", columns === 3 ? "grid-cols-3" : "grid-cols-1")}>
      {children}
    </dl>
  );
}

/**
 * One fact: its term above its value. The value is named by its term, so a
 * screen reader moving through the values hears which one it is on. A value
 * breaks anywhere rather than widen the grid; machine values are mono.
 */
export function Detail({ term, mono = false, children }: { term: string; mono?: boolean; children: ReactNode }) {
  const termId = useId();
  return (
    <div className="flex min-w-0 flex-col gap-1">
      <dt id={termId} className="text-caption text-muted-foreground">
        {term}
      </dt>
      <dd aria-labelledby={termId} className={cn("text-meta wrap-anywhere", mono && "font-mono")}>
        {children}
      </dd>
    </div>
  );
}
