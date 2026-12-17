import { ServerCrash } from "lucide-react";
import { RetryButton } from "../shared/LoadError";
import RouteMessage from "./RouteMessage";

// Every 503 is an operator's condition that can clear on its own, and the
// failed read is the screen's, so Retry loads the whole page again.
export default function ServiceUnavailable() {
  return (
    <RouteMessage
      icon={ServerCrash}
      title="Service unavailable"
      description="openplan can't do this right now. Contact your operator."
      action={<RetryButton onClick={() => globalThis.location.reload()} />}
    />
  );
}
