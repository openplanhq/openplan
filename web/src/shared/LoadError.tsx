import { RefreshCw } from "lucide-react";
import type { ReactNode } from "react";
import ErrorLine from "./ErrorLine";
import RequestIdNote from "./RequestIdNote";
import { buttonClass } from "./buttonClass";
import { cn } from "@/lib/utils";

// openplan UI's load failure: a line saying what failed to load, the request
// ID when the server faulted, and Retry. live announces it, for a failure that
// replaces what was on screen; lead is what stays above it, such as the
// page's trail.
export default function LoadError({
  children,
  error,
  onRetry,
  live = false,
  lead,
  as: Container = "div",
  className,
}: {
  children: ReactNode;
  error?: unknown;
  onRetry: () => void;
  live?: boolean;
  lead?: ReactNode;
  as?: "div" | "section";
  className?: string;
}) {
  return (
    <Container className={cn("flex flex-col items-start gap-3", className)}>
      {lead}
      <ErrorLine live={live}>{children}</ErrorLine>
      <RequestIdNote error={error} />
      <RetryButton onClick={onRetry} />
    </Container>
  );
}

// openplan UI's Retry: an outline button that tries again what failed.
export function RetryButton({ onClick }: { onClick: () => void }) {
  return (
    <button type="button" className={buttonClass("outline")} onClick={onClick}>
      <RefreshCw data-icon="inline-start" aria-hidden="true" />
      Retry
    </button>
  );
}
