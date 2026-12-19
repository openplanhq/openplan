import type { StackCapabilities } from "../auth/types";
import type { PlanResourceChange, TemplateRun, TemplateRunLog } from "../api/types";
import RunDetailScreen from "../features/runs/RunDetailScreen";
import { buildMe, buildStackTemplate, buildStackView } from "./builders";
import { json, noContent, stubRoutes } from "./fetch";
import { renderTemplateSection } from "./render";

// A run's page as the app mounts it, under its template's panel, and the
// server behind it: the stack, the template's runs, and the run's own reads
// and actions. Shared by the tests of the page and of the views it draws.

export const TEMPLATE_RUNS = "/v1/tenants/tenant-1/stack-templates/st-1/runs";

/** Where one of run-1's endpoints is: "" for the run itself, or "logs", "approve", ... */
export function runPath(...segments: string[]): string {
  return ["/v1/tenants/tenant-1/template-runs/run-1", ...segments].join("/");
}

export const page = <T,>(items: T[]) => json({ items, next_cursor: null });

type Answer = Response | (() => Response | Promise<Response>);

export interface RunServer {
  /** Who is looking: by default someone who may operate and approve. */
  capabilities?: Partial<StackCapabilities>;
  /** The template's runs list; by default the run alone. */
  listed?: TemplateRun[];
  /** The run's own read; by default the run. */
  read?: Answer;
  logs?: Answer;
  changes?: Answer;
  /** Each log's body, by the log's name. */
  bodies?: Record<string, Answer>;
  approve?: Answer;
  discard?: Answer;
  end?: Answer;
  /** Any other route, by path. */
  also?: Record<string, Answer>;
}

/** Serves run (run-1, unless the test says otherwise) on its template st-1. */
export function serveRun(
  run: TemplateRun,
  {
    capabilities = { can_operate: true, can_approve: true },
    listed = [run],
    read = json(run),
    logs = page<TemplateRunLog>([]),
    changes = page<PlanResourceChange>([]),
    bodies = {},
    approve = json({ ...run, status: "approved" }),
    discard = noContent(),
    end = noContent(),
    also = {}
  }: RunServer = {}
) {
  const bodyRoutes = Object.fromEntries(Object.entries(bodies).map(([name, body]) => [runPath("logs", name), body]));
  return stubRoutes({
    // The session, alive, for the check a refused live log makes.
    "/v1/me": json(buildMe()),
    "/v1/tenants/tenant-1/stacks/stack-1": json(buildStackView(capabilities, [buildStackTemplate()])),
    "/v1/tenants/tenant-1/attention": page([]),
    [TEMPLATE_RUNS]: page(listed),
    [runPath()]: read,
    [runPath("logs")]: logs,
    [runPath("changes")]: changes,
    [runPath("approve")]: approve,
    [runPath("discard")]: discard,
    [runPath("end")]: end,
    ...bodyRoutes,
    ...also
  });
}

/** Opens run #number's page. */
export function renderRunPage(number = 1) {
  return renderTemplateSection("runs/:runNumber", <RunDetailScreen />, { at: `runs/${number}` });
}
