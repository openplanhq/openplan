import { createLucideIcon } from "lucide-react";

// Templates that are applied: Lucide's layers, openplan's icon for templates,
// with its check in the corner the layers leave. Lucide has no such icon, so
// this is drawn from its own two on its own grid.
export default createLucideIcon("Applied", [
  ["path", { d: "M12.83 2.18a2 2 0 0 0-1.66 0L2.6 6.08a1 1 0 0 0 0 1.83l8.58 3.91a2 2 0 0 0 1.66 0l8.58-3.9a1 1 0 0 0 0-1.83z", key: "top" }],
  ["path", { d: "M2 12a1 1 0 0 0 .58.91l8.6 3.91a2 2 0 0 0 .82.18", key: "middle" }],
  ["path", { d: "M2 17a1 1 0 0 0 .58.91l8.6 3.91a2 2 0 0 0 .82.18", key: "bottom" }],
  ["path", { d: "m15 18 2.5 2.5L22 15.5", key: "check" }]
]);
