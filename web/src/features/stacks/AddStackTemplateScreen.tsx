import { useEffect, useId, useRef, useState } from "react";
import type { ReactNode } from "react";
import { Plus } from "lucide-react";
import { Link, useNavigate, useParams } from "react-router";
import {
  useAddTemplateToStackMutation,
  useStackQuery,
  useTemplateRevisionVariablesQuery,
  useTemplateRevisionsQuery,
  useTemplatesQuery
} from "../../api/queries";
import type { Template } from "../../api/types";
import { useAuth } from "../../auth/AuthContext";
import { useStackCapabilities } from "../../auth/useStackCapabilities";
import { useTenantID } from "../../auth/useTenantID";
import { buttonClass } from "../../shared/buttonClass";
import ErrorLine from "../../shared/ErrorLine";
import { fieldLabelClass, selectTriggerClass } from "../../shared/fieldClass";
import { useQueryErrorBoundary } from "../../shared/queryErrorBoundary";
import { activeRevisions, defaultRevision, templateDisplayName, templatesWithRevision } from "../templates/templateWorkflow";
import RevisionColumns from "../templates/RevisionColumns";
import { configFromVariableValues } from "./stackWorkflow";
import { stackTemplatePath } from "./templateSelection";
import TemplateSearch, { TemplateChoiceState, TemplateSource } from "./TemplateSearch";
import VariableFields from "./VariableFields";
import { apiErrorMessage, fieldsShown } from "../../api/problems";
import { useFieldErrors } from "../../shared/useFieldErrors";
import EmptyState from "../../shared/EmptyState";
import LoadError from "../../shared/LoadError";
import LoadingLine from "../../shared/LoadingLine";
import BusyIcon from "../../shared/BusyIcon";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { cn } from "@/lib/utils";

// /stacks/:stackId/templates/new — adding a template to the stack, in the
// stack page's panel, under a header of its own in place of a template's.
// The registry can hold hundreds of templates, so they are searched rather
// than listed (TemplateSearch). A pick closes the search, shows the template
// in its place with Change, reads its revisions and resolves to the
// template's latest (defaultRevision), never a newer commit from another
// branch synced into it (#747); the Revision select offers the rest, every
// branch's. Moving between commits afterwards is Change revision's job.
export default function AddStackTemplateScreen() {
  const tenantID = useTenantID();
  const { stackId = "" } = useParams<{ stackId: string }>();
  const canSetSecrets = useStackCapabilities(stackId)?.can_manage_access === true;
  const canPublish = useAuth().me?.global_capabilities.can_manage_templates === true;
  const navigate = useNavigate();
  const [chosenTemplateID, setChosenTemplateID] = useState("");
  // "" until someone picks a revision in the select: the template's latest.
  const [chosenRevisionID, setChosenRevisionID] = useState("");
  const [values, setValues] = useState<Record<string, string>>({});
  const [errorMessage, setErrorMessage] = useState("");
  const variableErrors = useFieldErrors("#/config/");
  // Change reopens the search over the chosen template, which stays until
  // another is picked.
  const [changingTemplate, setChangingTemplate] = useState(false);
  const chooseHeadingId = useId();
  const configureHeadingId = useId();
  // Whether the form is still on screen: someone who leaves while an add is
  // out has moved on, and the add landing must not take them back.
  const onScreenRef = useRef(false);
  useEffect(() => {
    onScreenRef.current = true;
    return () => {
      onScreenRef.current = false;
    };
  }, []);

  const stackName = useStackQuery(tenantID, stackId).data?.stack.name ?? "";
  const templatesQuery = useTemplatesQuery(tenantID);
  const boundary = useQueryErrorBoundary(templatesQuery.error);
  const templates = templatesWithRevision(templatesQuery.data ?? []);
  const repositoryCount = new Set(templates.map((template) => `${template.repo_owner}/${template.repo_name}`)).size;
  const chosenTemplate = templates.find((template) => template.id === chosenTemplateID) ?? null;

  const chosenRevisionsQuery = useTemplateRevisionsQuery(tenantID, chosenTemplate?.id ?? "");
  const chosenRevisions = chosenRevisionsQuery.data ?? [];
  const revisionsLoading = chosenTemplate !== null && chosenRevisionsQuery.isPending;
  const revisionsFailed = chosenTemplate !== null && chosenRevisionsQuery.status === "error";
  // Newest registered first, in the API's order (see activeRevisions), from
  // every branch synced into the template. Until one is picked, the install
  // defaults to latest, never simply the newest (#747); with no latest to
  // offer, nothing is chosen and the person picks.
  const chosenTemplateRevisions = activeRevisions(chosenRevisions);
  const latestRevision = chosenTemplate ? defaultRevision(chosenTemplate, chosenRevisions) : null;
  const chosenRevision =
    chosenTemplateRevisions.find((revision) => revision.id === chosenRevisionID) ?? (chosenRevisionID === "" ? latestRevision : null);

  const variablesQuery = useTemplateRevisionVariablesQuery(tenantID, chosenRevision?.id ?? "");
  const variables = variablesQuery.data ?? [];
  // The variables query keeps the previous revision's variables while it
  // fetches a new one, so only isFetching covers both a first fetch and a
  // switch.
  const variablesLoading = chosenRevision !== null && variablesQuery.isFetching;
  const variablesFailed = chosenRevision !== null && variablesQuery.status === "error";

  const addTemplateToStackMutation = useAddTemplateToStackMutation(tenantID, stackId);
  // Read by SessionProvider's proactive re-auth timer: it defers navigating
  // away while a `[data-unsaved='true']` element is mounted, so values typed
  // here are never wiped out by a background sign-in redirect.
  const hasUnsavedValues = Object.keys(values).length > 0;

  function handleChoose(templateID: string, revisionID: string) {
    setChosenTemplateID(templateID);
    setChosenRevisionID(revisionID);
    setValues({});
    setErrorMessage("");
    variableErrors.clear();
  }

  // Where focus goes once the search has closed and unmounted, so it is never
  // left on the page's body: after a pick, the first thing to fill in; after
  // Escape on Change, Change.
  const focusAfterPickRef = useRef(false);
  const focusChangeRef = useRef(false);
  const variableFieldsRef = useRef<HTMLDivElement>(null);
  const installButtonRef = useRef<HTMLButtonElement>(null);
  const changeButtonRef = useRef<HTMLButtonElement>(null);

  function handlePick(template: Template) {
    setChangingTemplate(false);
    // The template already chosen, picked again after Change, is a second
    // look, not a new choice: its revision and values stay.
    if (template.id === chosenTemplate?.id) {
      focusChangeRef.current = true;
      return;
    }
    focusAfterPickRef.current = true;
    handleChoose(template.id, "");
  }

  useEffect(() => {
    if (focusChangeRef.current && !changingTemplate) {
      focusChangeRef.current = false;
      changeButtonRef.current?.focus();
    }
  }, [changingTemplate]);

  // Waits for the revisions and the variables, since the first variable is
  // the target.
  useEffect(() => {
    if (!focusAfterPickRef.current || revisionsLoading || variablesLoading) {
      return;
    }
    focusAfterPickRef.current = false;
    const firstVariable = variableFieldsRef.current?.querySelector<HTMLElement>("input, textarea");
    const installButton = installButtonRef.current?.disabled ? null : installButtonRef.current;
    (firstVariable ?? installButton ?? changeButtonRef.current)?.focus();
  }, [revisionsLoading, variablesLoading, chosenTemplateID, chosenRevisionID]);

  async function handleInstall() {
    // variablesFailed guards the request itself, not just the button: without
    // the variables, configFromVariableValues would post an empty config as
    // if the template needed nothing.
    if (!chosenRevision || variablesLoading || variablesFailed) {
      return;
    }
    setErrorMessage("");
    variableErrors.clear();
    // A value that isn't JSON is refused here, under its field, before any request.
    const encoded = configFromVariableValues(variables, values);
    if (Object.keys(encoded.errors).length > 0) {
      variableErrors.set(encoded.errors);
      return;
    }
    try {
      const installed = await addTemplateToStackMutation.mutateAsync({
        template_revision_id: chosenRevision.id,
        config: encoded.config
      });
      if (onScreenRef.current) {
        navigate(stackTemplatePath(stackId, installed.id));
      }
    } catch (error) {
      // Each refused variable shows under its own input; the line says the rest.
      variableErrors.show(error);
      setErrorMessage(apiErrorMessage(error, "Request failed", fieldsShown("#/config/", variables.map((variable) => variable.name))));
    }
  }

  if (templatesQuery.status === "error" && boundary !== null) {
    return <>{boundary}</>;
  }

  let content: ReactNode;
  if (templatesQuery.status === "pending") {
    content = (
      <LoadingLine>Loading templates…</LoadingLine>
    );
  } else if (templatesQuery.status === "error") {
    content = (
      <LoadError error={templatesQuery.error} onRetry={() => void templatesQuery.refetch()}>
        Something went wrong while loading templates.
      </LoadError>
    );
  } else if (templates.length === 0) {
    content = (
      <EmptyState
        title="No templates registered yet"
        description={
          canPublish ? "Register a template, then add it to this stack." : "Templates appear here once someone who can publish registers one."
        }
        action={
          canPublish && (
            <Link to="/templates/new" className={cn(buttonClass("primary"), "pointer-coarse:h-11")}>
              <Plus data-icon="inline-start" aria-hidden="true" />
              Register template
            </Link>
          )
        }
      />
    );
  } else {
    content = (
      <>
        <section aria-labelledby={chooseHeadingId} className="flex max-w-140 flex-col gap-3">
          <h3 id={chooseHeadingId} className="text-section-title">
            Choose a template
          </h3>
          {chosenTemplate && !changingTemplate ? (
            // The picked ChoiceRow, with Change to search again.
            <div className="overflow-hidden rounded-lg border">
              <div className="flex min-h-13 flex-wrap items-center justify-between gap-x-4 gap-y-2 bg-primary-soft py-2 pr-2.5 pl-4">
                <span className="flex min-w-0 flex-col gap-0.5">
                  <span className="text-label text-primary-strong wrap-anywhere">{templateDisplayName(chosenTemplate)}</span>
                  <TemplateSource template={chosenTemplate} className="wrap-anywhere" />
                </span>
                <span className="flex shrink-0 items-center gap-3">
                  <TemplateChoiceState template={chosenTemplate} revisions={chosenRevisions} />
                  <button
                    ref={changeButtonRef}
                    type="button"
                    className={cn(buttonClass("outline"), "pointer-coarse:h-11")}
                    onClick={() => setChangingTemplate(true)}
                  >
                    Change
                  </button>
                </span>
              </div>
            </div>
          ) : (
            <TemplateSearch
              templates={templates}
              repositoryCount={repositoryCount}
              autoFocus={changingTemplate}
              onPick={handlePick}
              onDismiss={(reason) => {
                if (!changingTemplate) return;
                setChangingTemplate(false);
                focusChangeRef.current = reason === "escape";
              }}
            />
          )}
        </section>
        {revisionsLoading && (
          <LoadingLine>Loading revisions…</LoadingLine>
        )}
        {revisionsFailed && (
          <LoadError live error={chosenRevisionsQuery.error} onRetry={() => void chosenRevisionsQuery.refetch()}>
            Could not load this template's revisions.
          </LoadError>
        )}
        {chosenTemplate && chosenTemplateRevisions.length > 0 && (
          <section aria-labelledby={configureHeadingId} className="flex max-w-140 flex-col gap-4">
            <h3 id={configureHeadingId} className="text-section-title wrap-anywhere">
              Configure {templateDisplayName(chosenTemplate)}
            </h3>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="add-template-revision" className={fieldLabelClass}>
                Revision
              </Label>
              <Select
                value={chosenRevision?.id ?? null}
                onValueChange={(revisionID) => {
                  // Base UI types the value as nullable; picking can't unchoose a revision.
                  if (revisionID !== null) handleChoose(chosenTemplate.id, revisionID);
                }}
              >
                <SelectTrigger id="add-template-revision" className={selectTriggerClass}>
                  {/* SelectValue's children, so closed it draws the same columns as each option. */}
                  <SelectValue className="min-w-0">
                    {chosenRevision ? (
                      <RevisionColumns revision={chosenRevision} latest={chosenRevision.id === latestRevision?.id} className="text-meta text-foreground" />
                    ) : (
                      <span className="text-muted-foreground">Choose a revision</span>
                    )}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>
                  {chosenTemplateRevisions.map((candidate) => (
                    <SelectItem key={candidate.id} value={candidate.id} className="pointer-coarse:min-h-11">
                      <RevisionColumns revision={candidate} latest={candidate.id === latestRevision?.id} className="text-meta text-foreground" />
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            {/* The rest waits for a revision: with no latest to default to, the person picks one first. */}
            {chosenRevision && (
              <>
                {variablesLoading ? (
                  <LoadingLine>Loading variables…</LoadingLine>
                ) : variablesFailed ? (
                  // Not the empty message: a fetch that failed must never read as
                  // "this template declares no variables". Inline, so the picker
                  // stays usable.
                  <LoadError live error={variablesQuery.error} onRetry={() => void variablesQuery.refetch()}>
                    Could not load this template's variables.
                  </LoadError>
                ) : (
                  <div ref={variableFieldsRef}>
                    <VariableFields
                      variables={variables}
                      variableValues={values}
                      onVariableValueChange={(name, value) => {
                        setValues((current) => ({ ...current, [name]: value }));
                        variableErrors.clear(name);
                      }}
                      emptyMessage="This template declares no variables."
                      errors={variableErrors.errors}
                      // Not installed yet, so no Environment to link to: the row
                      // points at the template's own, once it's added.
                      secrets={{ canSet: canSetSecrets }}
                    />
                  </div>
                )}
                {errorMessage && <ErrorLine>{errorMessage}</ErrorLine>}
                <button
                  ref={installButtonRef}
                  type="button"
                  className={cn(buttonClass("primary"), "self-start pointer-coarse:h-11")}
                  disabled={variablesLoading || variablesFailed || addTemplateToStackMutation.isPending}
                  onClick={() => void handleInstall()}
                >
                  <BusyIcon busy={addTemplateToStackMutation.isPending} icon={Plus} />
                  Add template
                </button>
              </>
            )}
          </section>
        )}
      </>
    );
  }

  return (
    <section className="flex min-w-0 flex-col" data-unsaved={hasUnsavedValues ? "true" : undefined}>
      <div className="flex flex-wrap items-start justify-between gap-x-6 gap-y-3 border-b border-divider px-7 py-6">
        <div className="flex min-w-0 flex-col gap-2">
          <h2 className="font-heading text-title">Add template</h2>
          {stackName && <p className="text-meta text-muted-foreground wrap-anywhere">to {stackName}</p>}
        </div>
        <Link to={`/stacks/${stackId}`} className={cn(buttonClass("outline", "lg"), "pointer-coarse:h-11")}>
          Cancel
        </Link>
      </div>
      <div className="flex min-w-0 flex-col gap-7 px-7 pt-5 pb-7">{content}</div>
    </section>
  );
}
