import { createContext, useContext } from "react";
import type { Template, TemplateRevision } from "../../api/types";

interface TemplateContextValue {
  template: Template;
  /** Every revision of the template, newest first. */
  revisions: TemplateRevision[];
  /** The template's latest revision, which names and describes it. */
  latest: TemplateRevision;
}

// The template a page is about, for the tabs and controls inside it, which
// the page provides around its <Outlet />.
export const TemplateContext = createContext<TemplateContextValue | null>(null);

export function useTemplate(): TemplateContextValue {
  const value = useContext(TemplateContext);
  if (value === null) {
    throw new Error("useTemplate must be used inside a TemplatePanel");
  }
  return value;
}
