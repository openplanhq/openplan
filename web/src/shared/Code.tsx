/** A name a machine reads (a variable, a status), set in mono inside a sentence. */
export default function Code({ children }: { children: string }) {
  return <span className="font-mono text-code-foreground">{children}</span>;
}
