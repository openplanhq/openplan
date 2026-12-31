import type { ReactNode } from "react";

// openplan UI's Tag: a fact about a thing (a tag it carries, "sensitive",
// "latest"), drawn the same on every screen and never coloured by its value.
export default function Tag({ children }: { children: ReactNode }) {
  return (
    <span className="inline-flex h-6 max-w-full items-center rounded-sm border bg-canvas px-1.75 font-mono text-meta text-tag-foreground">
      {children}
    </span>
  );
}
