import type { ReactNode } from "react";

// openplan UI's Tag: a fact about a thing (a tag it carries, "sensitive",
// "latest"), drawn the same on every screen and never coloured by its value.
// One longer than its line is cut at its end, as nothing limits a stack's tags:
// title gives it whole.
export default function Tag({ title, children }: { title?: string; children: ReactNode }) {
  return (
    <span title={title} className="inline-flex h-6 max-w-full items-center rounded-sm border bg-canvas px-1.75 font-mono text-meta text-tag-foreground">
      <span className="overflow-hidden text-ellipsis whitespace-pre">{children}</span>
    </span>
  );
}
