import { Check, Copy } from "lucide-react";
import { useEffect, useState } from "react";
import { cn } from "@/lib/utils";

// How long the check stays after a copy.
const COPIED_MS = 1500;

// Copies a value a table had to cut, so a person can paste the whole of it
// into a terminal. The icon turns to a check for a moment and a screen reader
// hears "Copied". Where the browser has no clipboard at all (plain http on an
// internal hostname, which a self-hosted install can be) there is no button:
// one that does nothing is worse than none. A clipboard that refuses leaves
// things as they were; the value is still in the title and the page.
export default function CopyButton({ value, label, className }: { value: string; label: string; className?: string }) {
  // Counts copies, so a second one restarts the check's timer.
  const [copies, setCopies] = useState(0);

  useEffect(() => {
    if (copies === 0) return;
    const timer = setTimeout(() => setCopies(0), COPIED_MS);
    return () => clearTimeout(timer);
  }, [copies]);

  if (!navigator.clipboard) {
    return null;
  }

  const copy = () => {
    navigator.clipboard.writeText(value).then(
      () => setCopies((n) => n + 1),
      () => undefined
    );
  };

  const copied = copies > 0;
  const Icon = copied ? Check : Copy;
  return (
    <>
      <button
        type="button"
        aria-label={label}
        onClick={copy}
        className={cn(
          "inline-flex size-4 shrink-0 items-center justify-center rounded-sm text-subtle-foreground hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring",
          className
        )}
      >
        <Icon aria-hidden="true" className="size-3" strokeWidth={2.25} />
      </button>
      <span role="status" className="sr-only">
        {copied ? "Copied" : ""}
      </span>
    </>
  );
}
