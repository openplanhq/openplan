import { useEffect, useState } from "react";
import type { FormEvent } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Loader2, Plus } from "lucide-react";
import { Link, useNavigate } from "react-router";
import { isSyncSettled } from "../../api/polling";
import { apiErrorMessage } from "../../api/problems";
import { queryKeys } from "../../api/queryKeys";
import { useDeleteTemplateMutation, useRegisterTemplateMutation, useTemplateQuery, useTemplatesQuery } from "../../api/queries";
import type { Template } from "../../api/types";
import { useTenantID } from "../../auth/useTenantID";
import { buttonClass } from "../../shared/buttonClass";
import ErrorPanel from "../../shared/ErrorPanel";
import Field from "../../shared/Field";
import { inputClass } from "../../shared/fieldClass";
import BusyIcon from "../../shared/BusyIcon";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/utils";
import { syncFailureWords } from "./syncFailure";
import { rootPathOf } from "./templateLinks";
import { templatePath } from "./templateRoutes";

const DEFAULTS = { owner: "hashicorp", repo: "", ref: "main", path: "." };

// /templates/new: Register template, inside the page's panel, in place of a
// template's header. Registration is asynchronous: the POST returns the
// template, whose latest_sync is followed until it settles. While it runs the
// fields are locked and a status row says what is happening. When it
// succeeds, the template opens once the refreshed list holds it with a
// revision; registering a source again syncs it again and opens the same
// template. A failure keeps the fields as typed and says so in an
// ErrorPanel: headed by its cause and followed by the next step where the
// sync named one, as Sync words it on a template, the server's reason behind
// Show details; otherwise a generic headline over the server's reason. Since
// that says nothing was registered, a failed sync's template that has no
// revision is deleted:
// left in the list, registering again with a root path fixed would add a
// second template beside it, the path being what identifies one (#820).
export default function RegisterTemplatePanel() {
  const tenantID = useTenantID();
  const [repoOwner, setRepoOwner] = useState(DEFAULTS.owner);
  const [repoName, setRepoName] = useState(DEFAULTS.repo);
  const [sourceRef, setSourceRef] = useState(DEFAULTS.ref);
  const [rootPath, setRootPath] = useState(DEFAULTS.path);
  // The template the last attempt registered, followed while its sync runs,
  // or why it failed when nothing is left to read that from: the server's
  // refusal, or the template as last read, whose sync failed, once it is
  // deleted. One state, so the panel never follows a template it deleted.
  const [attempt, setAttempt] = useState<{ templateID: string; error: string; deleted: Template | null }>({ templateID: "", error: "", deleted: null });
  const { templateID } = attempt;

  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const registerTemplateMutation = useRegisterTemplateMutation(tenantID);
  const deleteTemplateMutation = useDeleteTemplateMutation(tenantID);
  const templateQuery = useTemplateQuery(tenantID, templateID);
  const templates = useTemplatesQuery(tenantID).data ?? [];

  const sync = templateQuery.data?.latest_sync ?? null;
  const status = sync?.status ?? null;
  const settled = status !== null && isSyncSettled(status);
  const pollError = templateID !== "" && templateQuery.isError ? apiErrorMessage(templateQuery.error, "Request failed") : "";
  const succeeded = status === "synced" || status === "up_to_date";
  const opened = succeeded && templates.some((template) => template.id === templateID && template.latest_template_revision_id !== "");
  // Synced, but the refetched list does not hold the template with its
  // revision yet, so it cannot open: still registering, as far as anyone can
  // tell.
  //
  // One refetch is enough to end it. The sync records its revision and
  // itself done in one transaction, so a list fetched after this poll reads
  // synced holds it. A refetch that fails puts the list query in error, and TemplatesPage
  // draws its error and Retry in place of this panel.
  const opening = succeeded && !opened;

  const busy = registerTemplateMutation.isPending || (templateID !== "" && !settled && pollError === "") || opening;
  // Stalled counts as failed: the sync did not finish.
  const failed = settled && !succeeded;
  // The template whose sync failed, read while it is followed or kept once
  // it is deleted.
  const failedTemplate = attempt.deleted ?? (failed ? (templateQuery.data ?? null) : null);
  const failedSync = failedTemplate?.latest_sync ?? null;
  const syncError = failedTemplate ? failedSync?.error_summary || "Registration failed" : "";
  // Without a revision, no stack can have installed it; a stalled sync still
  // running across the delete finds its template gone and ends.
  const leftover = failed && templateQuery.data?.latest_template_revision_id === "";
  // Registering again before the delete lands could find the template it is
  // about to delete.
  const removing = deleteTemplateMutation.isPending;
  const failure = attempt.error || pollError || syncError;
  // A poll that fails says nothing about the registration itself, which may
  // still finish; registering again now could race it.
  const unchecked = attempt.error === "" && pollError !== "";
  const words = failedTemplate && failedSync && !unchecked && attempt.error === "" ? syncFailureWords(failedTemplate, failedSync, "register") : null;

  useEffect(() => {
    if (templateID === "") {
      return;
    }
    // The template exists from the moment it is registered, whatever its
    // sync does, so the list shows it at once; a sync that succeeds writes
    // the revision, which only a refetch of the list shows.
    void queryClient.invalidateQueries({ queryKey: queryKeys.templates(tenantID), exact: true });
  }, [templateID, succeeded, queryClient]);

  useEffect(() => {
    if (!leftover) {
      return;
    }
    // Stop following the template first, so its poll never reads the 404
    // (retried for seconds with the form locked), and keep its failed sync,
    // which goes with it. A delete that fails leaves the template listed as
    // sync failed, for its own page's Delete.
    setAttempt({ templateID: "", error: "", deleted: templateQuery.data ?? null });
    deleteTemplateMutation.mutate(templateID);
  }, [leftover]);

  useEffect(() => {
    if (opened) {
      navigate(templatePath(templateID), { replace: true });
    }
  }, [opened, templateID, navigate]);

  // Read by SessionProvider's proactive re-auth timer: it defers navigating
  // away while a `[data-unsaved='true']` element is mounted, so a half-filled
  // form is never wiped out by a background sign-in redirect.
  const hasUnsaved = repoOwner !== DEFAULTS.owner || repoName !== DEFAULTS.repo || sourceRef !== DEFAULTS.ref || rootPath !== DEFAULTS.path;
  const path = rootPathOf(rootPath);
  const target = `${repoOwner.trim()}/${repoName.trim()}${path === null ? "" : ` · ${path}`} at ${sourceRef.trim()}`;

  async function handleRegister(event: FormEvent) {
    event.preventDefault();
    if (busy) {
      return;
    }
    // Drop any earlier attempt, so a retry follows its own sync.
    setAttempt({ templateID: "", error: "", deleted: null });
    try {
      const registered = await registerTemplateMutation.mutateAsync({ repo_owner: repoOwner, repo_name: repoName, source_ref: sourceRef, root_path: rootPath });
      setAttempt({ templateID: registered.id, error: "", deleted: null });
    } catch (error) {
      setAttempt({ templateID: "", error: apiErrorMessage(error, "Request failed"), deleted: null });
    }
  }

  return (
    <section className="flex min-w-0 flex-col" data-unsaved={hasUnsaved ? "true" : undefined}>
      <div className="flex flex-wrap items-start justify-between gap-x-6 gap-y-3 border-b border-divider px-7 py-6">
        <div className="flex min-w-0 flex-col gap-2">
          <h2 className="font-heading text-title">Register template</h2>
          <p className="text-meta text-muted-foreground">from a Git repository</p>
        </div>
        <Link to="/templates" className={cn(buttonClass("outline", "lg"), "pointer-coarse:h-11")}>
          Cancel
        </Link>
      </div>
      <form className="flex max-w-140 min-w-0 flex-col gap-5 px-7 pt-5 pb-7" onSubmit={(event) => void handleRegister(event)}>
        <p className="text-meta text-muted-foreground">
          openplan clones the repository, reads the module's variables and its <span className="font-mono text-code-foreground">template.yaml</span>, and
          registers the commit the ref points at.
        </p>
        {/* Owner and Repository grow side by side, and wrap on a phone. */}
        <div className="flex flex-wrap gap-x-2 gap-y-4">
          <Field id="template-repo-owner" label="Owner" hint="The GitHub organization or user." className="flex-1 basis-50">
            {(control) => <Input {...control} value={repoOwner} onChange={(event) => setRepoOwner(event.target.value)} disabled={busy} className={inputClass} />}
          </Field>
          <Field id="template-repo-name" label="Repository" hint="The repository name." className="flex-1 basis-50">
            {(control) => <Input {...control} value={repoName} onChange={(event) => setRepoName(event.target.value)} disabled={busy} className={inputClass} />}
          </Field>
        </div>
        <Field id="template-source-ref" label="Ref" hint="A branch or a tag. On a branch, Sync picks up new commits.">
          {(control) => <Input {...control} value={sourceRef} onChange={(event) => setSourceRef(event.target.value)} disabled={busy} className={inputClass} />}
        </Field>
        <Field id="template-root-path" label="Root path" hint="The module's directory in the repository, or . when the module is at its root.">
          {(control) => <Input {...control} value={rootPath} onChange={(event) => setRootPath(event.target.value)} disabled={busy} className={inputClass} />}
        </Field>
        {/* The status region is always mounted, empty while idle, so the
            progress row is announced when it arrives, as a region inserted
            with its words already in it may not be. It shares a column with
            the button, and the row's top margin stands in for the form's gap,
            so the empty region adds no space. */}
        <div className="flex flex-col">
          <button type="submit" className={cn(buttonClass("primary"), "self-start pointer-coarse:h-11")} disabled={busy || removing}>
            <BusyIcon busy={busy} icon={Plus} />
            Register template
          </button>
          <div role="status">
            {busy && (
              <div className="mt-5 flex items-start gap-3 rounded-lg border px-5 py-4">
                <Loader2 aria-hidden="true" className="mt-0.5 size-4 shrink-0 animate-spin text-muted-foreground" />
                <span className="flex min-w-0 flex-col gap-1">
                  <span className="text-label">
                    Registering <span className="font-mono text-meta wrap-anywhere">{target}</span>
                  </span>
                  <span className="text-meta text-muted-foreground">
                    Cloning the repository and reading the module. The template opens here when it is registered.
                  </span>
                </span>
              </div>
            )}
          </div>
        </div>
        {failure !== "" && !busy && (
          <ErrorPanel
            title={unchecked ? "Could not check on this registration" : (words?.cause ?? "Could not register this template")}
            details={failure}
            detailsCollapsed={words !== null}
          >
            {unchecked ? "It may still finish. Reload the page before registering it again." : (words?.next ?? "Check the fields and register it again.")}
          </ErrorPanel>
        )}
      </form>
    </section>
  );
}
