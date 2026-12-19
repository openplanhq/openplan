import { useQueryClient } from "@tanstack/react-query";
import { BookMarked, Folder, GitBranch, Trash2 } from "lucide-react";
import type { LucideIcon } from "lucide-react";
import type { ReactNode } from "react";
import { Outlet, useLocation, useNavigate, useParams } from "react-router";
import { apiErrorMessage, classifyQueryError, isProblem } from "../../api/problems";
import { queryKeys } from "../../api/queryKeys";
import { useDeleteTemplateMutation, useTemplateRevisionsQuery, useTemplatesQuery } from "../../api/queries";
import { problemTypes } from "../../api/types";
import RequireCapability from "../../auth/RequireCapability";
import { useTenantID } from "../../auth/useTenantID";
import Breadcrumb from "../../shared/Breadcrumb";
import { Breakable, piecesAfter } from "../../shared/breakAfter";
import { buttonClass } from "../../shared/buttonClass";
import ErrorPanel from "../../shared/ErrorPanel";
import ExternalLink from "../../shared/ExternalLink";
import InlineConfirm from "../../shared/InlineConfirm";
import PageHeader from "../../shared/PageHeader";
import { useQueryErrorBoundary } from "../../shared/queryErrorBoundary";
import UnderlineTabs from "../../shared/UnderlineTabs";
import { TemplateContext } from "./templateContext";
import { moduleTreeURL, repositoryURL, rootPathOf } from "./templateLinks";
import { TemplateRefStep, useTemplateRefChange } from "./TemplateRefStep";
import { templatePath, templatesTrail, templateTabOf } from "./templateRoutes";
import type { TemplatesLocationState } from "./templatesPageOutlet";
import TemplateSync from "./TemplateSync";
import { templateDisplayName, templateLatest } from "./templateWorkflow";
import { useInlineStep } from "./useInlineStep";
import LoadError from "../../shared/LoadError";
import Tag from "../../shared/Tag";
import LoadingLine from "../../shared/LoadingLine";
import { cn } from "@/lib/utils";

const cardClass = "overflow-clip rounded-panel border bg-card";

// A template's page: its header (the trail back to Templates, the name, where
// it lives on GitHub, and, for people who can publish, Delete, Change ref and
// Sync), then a card with what it is for, its latest sync, and its Variables
// and Revisions tabs, which the route below draws into <Outlet />. Delete and
// Change ref open their steps at the top of the card, under the header.
//
// The page reads the templates, so a link straight to it says it is loading
// rather than that the template is missing, and the template's revisions,
// for its commit and variables. TemplateScreen keys it on the template, so
// each template's page reads both afresh on mounting: a Sync or a
// registration the person walked away from shows its commit when they come
// back.
export default function TemplatePanel() {
  const tenantID = useTenantID();
  const id = useParams<{ templateId: string }>().templateId ?? "";
  const templatesQuery = useTemplatesQuery(tenantID);
  const boundary = useQueryErrorBoundary(templatesQuery.error);
  const template = templatesQuery.data?.find((candidate) => candidate.id === id) ?? null;
  const revisionsQuery = useTemplateRevisionsQuery(tenantID, template?.id ?? "");
  const revisions = revisionsQuery.data ?? [];
  const latest = (template && templateLatest(template, revisions)) ?? undefined;
  const tab = templateTabOf(useLocation().pathname);
  const remove = useTemplateDelete(id);
  const refChange = useTemplateRefChange(id);

  if (templatesQuery.isError && boundary !== null) {
    return <>{boundary}</>;
  }

  const current = template ? templateDisplayName(template) : undefined;
  if (templatesQuery.isPending || (template !== null && revisionsQuery.isPending)) {
    return (
      <TemplateNote current={current}>
        <LoadingLine className="px-7 py-6">Loading template…</LoadingLine>
      </TemplateNote>
    );
  }

  const failedQuery = templatesQuery.isError ? templatesQuery : revisionsQuery.isError ? revisionsQuery : null;
  if (failedQuery !== null) {
    return (
      <TemplateNote current={current}>
        <LoadError className="px-7 py-6" error={failedQuery.error} onRetry={() => void failedQuery.refetch()}>
          Something went wrong while loading this template.
        </LoadError>
      </TemplateNote>
    );
  }

  if (template === null) {
    return (
      <TemplateNote>
        <p className="px-7 py-6 text-meta text-muted-foreground">That template is not registered.</p>
      </TemplateNote>
    );
  }

  // Registered, but no sync has recorded a revision yet: its first sync is
  // still running, or it failed. There is no commit, description, variable or
  // revision to show, so the card holds what TemplateSync says about why,
  // from the template's latest_sync, under any step Delete or Change ref
  // opened.
  const description = template.description.trim();
  const rootPath = rootPathOf(template.root_path);

  const name = templateDisplayName(template);
  // Delete and Change ref sit just before Sync, at the right of the header,
  // Small Subtle buttons like it. All three are for people who can publish,
  // so they come and go together. Each opens its step at the top of the
  // card, one at a time.
  const actions = (
    <RequireCapability capability="can_manage_templates">
      <button
        ref={remove.triggerRef}
        type="button"
        className={cn(buttonClass("subtle", "sm"), "pointer-coarse:h-11")}
        aria-expanded={remove.open}
        onClick={() => {
          refChange.dismiss();
          remove.ask();
        }}
      >
        <Trash2 data-icon="inline-start" aria-hidden="true" strokeWidth={2.42} className="size-3.25" />
        Delete
      </button>
      <button
        ref={refChange.triggerRef}
        type="button"
        className={cn(buttonClass("subtle", "sm"), "pointer-coarse:h-11")}
        aria-expanded={refChange.open}
        onClick={() => {
          remove.dismiss();
          refChange.ask();
        }}
      >
        <GitBranch data-icon="inline-start" aria-hidden="true" strokeWidth={2.42} className="size-3.25" />
        Change ref
      </button>
    </RequireCapability>
  );
  const refStep = refChange.open ? (
    <TemplateRefStep
      currentRef={template.source_ref}
      busy={refChange.busy}
      refusal={refChange.refusal}
      onChange={(sourceRef) => void refChange.change(sourceRef)}
      onCancel={refChange.cancel}
    />
  ) : null;
  // The question, or why the server refused, at the top of the card: just
  // under Delete, and above the description it would otherwise push away.
  const deleteStep = remove.open ? (
    <InlineConfirm
      question={`Delete ${name}?`}
      confirmLabel="Delete template"
      confirmIcon={Trash2}
      busy={remove.busy}
      onConfirm={() => void remove.confirm(name)}
      onCancel={remove.cancel}
    >
      {latest ? "Stacks can no longer add it, and its revisions go with it." : undefined}
    </InlineConfirm>
  ) : remove.refusal === "in-use" ? (
    <ErrorPanel title="Can't delete this template">
      A stack still has it installed. Destroy it on that stack, then delete the template.
    </ErrorPanel>
  ) : remove.refusal !== null ? (
    <ErrorPanel title="Could not delete this template" details={remove.refusal.message} />
  ) : null;
  const source = (
    <ul aria-label="Source on GitHub" className="flex min-w-0 flex-wrap items-start gap-x-6 gap-y-2 text-caption">
      <SourceFact icon={BookMarked} term="Repository" href={repositoryURL(template)}>
        {`${template.repo_owner}/${template.repo_name}`}
      </SourceFact>
      <SourceFact icon={Folder} term="Path" href={moduleTreeURL(template)} mono={rootPath !== null}>
        {rootPath ?? "repository root"}
      </SourceFact>
      <SourceFact icon={GitBranch} term="Ref">
        {template.source_ref}
      </SourceFact>
    </ul>
  );
  // Before a revision there is no template.yaml read yet, so no
  // description to miss.
  const descriptionLine =
    description !== "" ? (
      <p className="max-w-170 text-meta text-foreground">{description}</p>
    ) : (
      <RequireCapability capability="can_manage_templates">
        <p className="text-caption text-muted-foreground">No description</p>
      </RequireCapability>
    );
  const about =
    latest &&
    (template.tags.length > 0 ? (
      <div className="flex flex-col gap-3">
        {descriptionLine}
        <div className="flex flex-wrap gap-2">
          {template.tags.map((tag) => (
            <Tag key={tag}>{tag}</Tag>
          ))}
        </div>
      </div>
    ) : (
      descriptionLine
    ));

  // One tree whether or not there is a revision yet, so TemplateSync stays
  // mounted when a first sync lands one, and its outcome stays in view.
  return (
    <TemplateContext.Provider value={latest ? { template, revisions, latest } : null}>
      <TemplateSync template={template}>
        {(sync) => (
          <>
            <PageHeader
              title={name}
              trail={templatesTrail}
              action={
                // The actions, then Sync, 4px apart. Pulled out by their own
                // padding, so Sync's words end on the content's edge.
                <div className="-mr-2.5 flex shrink-0 items-start gap-1">
                  {actions}
                  {sync.button}
                </div>
              }
            >
              {source}
            </PageHeader>
            <div className={cardClass}>
              <div className={cn("flex flex-col gap-5 px-7 pt-6", latest ? "border-b border-divider" : "pb-7")}>
                {deleteStep}
                {refStep}
                {about}
                {sync.outcome}
                {latest && (
                  <UnderlineTabs
                    label="Template sections"
                    tabs={[
                      { to: templatePath(id, "variables"), label: "Variables", current: tab === "variables" },
                      { to: templatePath(id, "revisions"), label: "Revisions", current: tab === "revisions" }
                    ]}
                  />
                )}
              </div>
              {latest && (
                <div className="flex min-w-0 flex-col gap-3 px-7 pt-5 pb-7">
                  <Outlet />
                </div>
              )}
            </div>
          </>
        )}
      </TemplateSync>
    </TemplateContext.Provider>
  );
}

// A template page with only a line to show yet (loading, a failure, a
// template that isn't there): the trail back to the list, over a card
// holding the line.
function TemplateNote({ current = "Template", children }: { current?: string; children: ReactNode }) {
  return (
    <>
      <Breadcrumb crumbs={templatesTrail} current={current} className="mb-5" />
      <div className={cardClass}>{children}</div>
    </>
  );
}

type DeleteRefusal = "in-use" | { message: string };

// Deleting a template: Delete asks first, in place, then calls the server.
// Gone, it sends the person to /templates, which says what was deleted over
// the list without it. Refused because a stack still has it
// installed (409 template-in-use), it says so; nothing on screen could have told, since
// the API doesn't say whether a stack uses a template. A template someone
// else deleted first (404) ends where a delete does. The question and the
// refusal are a step useInlineStep keeps.
function useTemplateDelete(id: string) {
  const tenantID = useTenantID();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const deleteTemplateMutation = useDeleteTemplateMutation(tenantID);
  const step = useInlineStep<DeleteRefusal>(id);
  const busy = deleteTemplateMutation.isPending;

  return {
    ...step,
    busy,
    async confirm(name: string) {
      if (busy) {
        return;
      }
      try {
        await deleteTemplateMutation.mutateAsync(id);
      } catch (error) {
        if (classifyQueryError(error) !== 404) {
          if (step.stillOpen()) {
            step.close();
            step.refuse(isProblem(error, problemTypes.templateInUse) ? "in-use" : { message: apiErrorMessage(error, "Request failed") });
            // The confirm that held focus is gone; Delete is where to try again.
            step.triggerRef.current?.focus();
          }
          return;
        }
        // The mutation only clears its reads on success; the list must drop
        // the template here too.
        await queryClient.invalidateQueries({ queryKey: queryKeys.templates(tenantID), exact: true });
      }
      if (step.stillHere()) {
        // Replace: Back must not return to the address of a template that is gone.
        const state: TemplatesLocationState = { deletedTemplate: name };
        navigate("/templates", { replace: true, state });
      }
    }
  };
}

// One fact of the source line: an icon saying what it is (its word is in a
// tooltip, and for a screen reader in the link or ahead of the value), then
// its value, a link to GitHub when it has one. The ref has none: the path's
// link already opens the module at it, and the commit is the sync line's and
// the Revisions tab's (owner's design, 2026-12-18). The facts flow left to
// right and wrap as whole facts, so a path or a branch reads on one line;
// only a value wider than the page wraps inside itself, after a "/" or "-",
// never cut, never mid-name.
function SourceFact({ icon: Icon, term, href, mono = true, children }: { icon: LucideIcon; term: string; href?: string; mono?: boolean; children: string }) {
  return (
    <li className="flex min-w-0 items-start gap-1.5">
      <span title={term} className="mt-px flex shrink-0 text-subtle-foreground">
        <Icon aria-hidden="true" className="size-3.5" />
      </span>
      {href ? (
        <ExternalLink href={href} site="GitHub" term={term} mono={mono} className="text-caption">
          {children}
        </ExternalLink>
      ) : (
        <>
          <span className="sr-only">{term}: </span>
          {/* Wrapping as a link's value does: only after a "/" or "-". */}
          <span className={cn("min-w-0 text-caption text-foreground wrap-anywhere", mono && "font-mono")}>
            <Breakable pieces={piecesAfter(children, "/-")} />
          </span>
        </>
      )}
    </li>
  );
}
