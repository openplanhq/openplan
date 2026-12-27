import { matchPath } from "react-router";
import type { StackTemplate } from "../../api/types";

/** The tabs of a template's panel, each its own route below the template. */
export type TemplateTab = "runs" | "variables" | "environment" | "cloud-credentials" | "settings";

/**
 * The template the stack's page opens on when the URL names none: the first
 * with a plan waiting for approval, else the first whose destroy failed, else
 * the first. What needs a person is what someone most likely came for.
 */
export function defaultStackTemplate(templates: StackTemplate[]): StackTemplate | null {
  return (
    templates.find((stackTemplate) => stackTemplate.pending_plan_run_id !== "") ??
    templates.find((stackTemplate) => stackTemplate.lifecycle === "failed") ??
    templates[0] ??
    null
  );
}

/**
 * The tab a path belongs to. A run belongs to Runs and Change revision to
 * Settings; anywhere else on the stack's page, Runs.
 */
export function templateTabOf(pathname: string): TemplateTab {
  const match = matchPath("/stacks/:stackId/templates/:stackTemplateId/:section/*", pathname);
  switch (match?.params.section) {
    case "variables":
      return "variables";
    case "environment":
      return "environment";
    case "cloud-credentials":
      return "cloud-credentials";
    case "settings":
    case "change-revision":
      return "settings";
    default:
      return "runs";
  }
}

/** The stack's own sections, each drawn in the panel beside its templates. */
export type StackSection = "environment" | "cloud-credentials" | "access" | "settings";

/** The stack section a path is on, or null on a template or the stack's index. */
export function stackSectionOf(pathname: string): StackSection | null {
  const match = matchPath("/stacks/:stackId/:section", pathname);
  switch (match?.params.section) {
    case "environment":
      return "environment";
    case "cloud-credentials":
      return "cloud-credentials";
    case "access":
      return "access";
    case "settings":
      return "settings";
    default:
      return null;
  }
}

/** Where a template's tab lives, or Change revision, which sits under Settings. */
export function stackTemplatePath(stackId: string, stackTemplateId: string, section: TemplateTab | "change-revision" = "runs"): string {
  return `/stacks/${stackId}/templates/${stackTemplateId}/${section}`;
}

/** Where one of a template's runs is read, nested under Runs so that tab stays lit. */
export function stackTemplateRunPath(stackId: string, stackTemplateId: string, runNumber: number): string {
  return `${stackTemplatePath(stackId, stackTemplateId, "runs")}/${runNumber}`;
}

/** The stacks index with one stack selected, as its list row links to it. */
export function stacksPath(selectedStackId: string): string {
  return `/stacks?stack=${encodeURIComponent(selectedStackId)}`;
}
