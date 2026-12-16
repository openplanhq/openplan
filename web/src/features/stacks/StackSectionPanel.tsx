import type { ReactNode } from "react";

// The panel one of the stack's own sections draws beside the rail, as a
// template's panel does: the section's name over what it covers, then its
// content. The line says the section is the whole stack's, since a template's
// panel has tabs of the same names (Environment, Cloud credentials).
export default function StackSectionPanel({ title, scope, children }: { title: string; scope: ReactNode; children: ReactNode }) {
  return (
    <div className="flex min-w-0 flex-col">
      <div className="flex min-w-0 flex-col gap-2 border-b border-divider px-7 py-6">
        <h2 className="font-heading text-title wrap-anywhere">{title}</h2>
        <p className="text-meta text-muted-foreground wrap-anywhere">{scope}</p>
      </div>
      <div className="flex min-w-0 flex-col px-7 pt-5 pb-7">{children}</div>
    </div>
  );
}
