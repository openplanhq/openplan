import type { ReactNode } from "react";
import type { Template, TemplateLatestSync, TemplateSyncErrorCode } from "../../api/types";
import { modulePath } from "./templateLinks";

/** A failed sync in words: what went wrong, and what to do about it. */
export interface SyncFailureWords {
  /** The headline: the cause, on one line. */
  cause: ReactNode;
  /** The next step, in one or two sentences. */
  next: ReactNode;
}

// The causes a sync names with a code (TemplateSyncErrorCode in
// docs/openapi.yaml), said as a person fixes them (#455). Where the failure
// is read decides the next step: on the register form the fields are the
// fix, while a registered template can change only its ref, so a moved
// repository or module is registered anew. A code this client doesn't know,
// or none, has no words: the caller falls back to a generic headline over the
// server's reason.
//
// The values named are the sync's own, as it ran (its ref, the template's
// repository and root path), never the form's fields, which may have been
// edited since.
export function syncFailureWords(
  template: Pick<Template, "repo_owner" | "repo_name" | "root_path">,
  sync: Pick<TemplateLatestSync, "error_code" | "source_ref">,
  readOn: "register" | "sync"
): SyncFailureWords | null {
  const repo = <Value>{`${template.repo_owner}/${template.repo_name}`}</Value>;
  const ref = <Value>{sync.source_ref}</Value>;
  const path = modulePath(template.root_path);
  const register = readOn === "register";
  switch (sync.error_code as TemplateSyncErrorCode) {
    case "ref_not_found":
      return {
        cause: <>{repo} has no branch or tag {ref}</>,
        next: register ? "Check the ref, or push it to GitHub first." : "Push it to GitHub, or change the template's ref."
      };
    case "repo_not_found":
      return {
        cause: <>openplan can't find {repo} on GitHub</>,
        next: (
          <>
            {register && "Check the owner and repository. "}
            If it's private, ask a GitHub organization admin to install the openplan GitHub App on it.
            {!register && " If it was renamed, register it under its new name."}
          </>
        )
      };
    case "root_path_not_found":
      return {
        cause: (
          <>
            {repo} has no directory <Value>{path}</Value> at {ref}
          </>
        ),
        next: register ? (
          "Check the root path: the module's directory, or . for the repository's root."
        ) : (
          <>Restore it on {ref}, or register the module at its new path.</>
        )
      };
    case "module_invalid":
      return {
        cause: path === "" ? "The module at the repository's root has an error" : <>The module in <Value>{path}</Value> has an error</>,
        next: (
          <>
            Show details says what's wrong. Fix it on {ref} {register ? "and register it again." : "and sync again."}
          </>
        )
      };
    default:
      return null;
  }
}

function Value({ children }: { children: ReactNode }) {
  return <span className="font-mono wrap-anywhere">{children}</span>;
}
