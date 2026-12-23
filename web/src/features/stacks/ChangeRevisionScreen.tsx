import { useState } from "react";
import { GitBranch, RefreshCw } from "lucide-react";
import { Link, useNavigate } from "react-router";
import { useTemplateQuery, useTemplateRevisionVariablesQuery, useTemplateRevisionsQuery, useChangeStackTemplateRevisionMutation } from "../../api/queries";
import { useStackCapabilities } from "../../auth/useStackCapabilities";
import { useTenantID } from "../../auth/useTenantID";
import { buttonClass } from "../../shared/buttonClass";
import ErrorLine from "../../shared/ErrorLine";
import { fieldLabelClass, selectTriggerClass } from "../../shared/fieldClass";
import { useQueryErrorBoundary } from "../../shared/queryErrorBoundary";
import { lifecycleLockReason } from "../runs/lockReasons";
import RevisionColumns from "../templates/RevisionColumns";
import RevisionSubject from "../templates/RevisionSubject";
import { defaultRevision, latestContains, shortCommitSHA } from "../templates/templateWorkflow";
import { useStackTemplate } from "./stackTemplateContext";
import {
  configFromVariableValues,
  partitionRevisionChangeVariables,
  revisionChangeCandidates,
  variableValuesFromConfig
} from "./stackWorkflow";
import { stackTemplatePath } from "./templateSelection";
import VariableFields from "./VariableFields";
import { apiErrorMessage, fieldsShown } from "../../api/problems";
import { useFieldErrors } from "../../shared/useFieldErrors";
import LoadError from "../../shared/LoadError";
import LoadingLine from "../../shared/LoadingLine";
import BusyIcon from "../../shared/BusyIcon";
import Breadcrumb from "../../shared/Breadcrumb";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { cn } from "@/lib/utils";

// /stacks/:stackId/templates/:stackTemplateId/change-revision — moving the template
// to another revision of the same template, under Settings. The
// candidates are filtered to the valid ones and what the change does to the
// config is stated outright. The panel around it names the template and
// handles one the stack does not have.
export default function ChangeRevisionScreen() {
  const tenantID = useTenantID();
  const { stackId, stackTemplate } = useStackTemplate();
  const canSetSecrets = useStackCapabilities(stackId)?.can_manage_access === true;
  const navigate = useNavigate();
  const [chosenTargetID, setChosenTargetID] = useState("");
  const [editedValues, setEditedValues] = useState<Record<string, string>>({});
  const [errorMessage, setErrorMessage] = useState("");
  const variableErrors = useFieldErrors("#/config/");

  const templateRevisionsQuery = useTemplateRevisionsQuery(tenantID, stackTemplate.template_id);
  // The template names latest; waited on with the revisions, or the form would
  // draw with nothing chosen and then jump to latest.
  const templateQuery = useTemplateQuery(tenantID, stackTemplate.template_id);
  const template = templateQuery.data;
  const revisions = templateRevisionsQuery.data ?? [];
  const candidates = revisionChangeCandidates(revisions, stackTemplate);
  // What the picker lists: the candidates and, in its place among them, the
  // revision the template runs, so the list says where the template stands as
  // well as where it can go. That one carries the check, and can't be chosen.
  const listed = revisions.filter((revision) => revision.id === stackTemplate.desired_template_revision_id || candidates.includes(revision));
  // Latest, as the template's other screens mark it: never simply the newest
  // revision, which can be another branch's commit (#747).
  const latestID = template ? defaultRevision(template, revisions)?.id : undefined;
  // Preselected only when latest is a candidate. A stack already on latest
  // has nothing to default to, and the newest other revision may be an
  // unmerged branch, so the person picks.
  const targetRevision =
    candidates.find((revision) => revision.id === chosenTargetID) ?? candidates.find((revision) => revision.id === latestID) ?? null;

  // The stack runs a branch the template's latest doesn't contain, and latest
  // is what it would move to. Not known claims nothing.
  const installed = revisions.find((revision) => revision.id === stackTemplate.desired_template_revision_id);
  const leavesBranch = targetRevision !== null && targetRevision.id === latestID && template && installed && latestContains(template, installed) === false;

  const currentVariablesQuery = useTemplateRevisionVariablesQuery(tenantID, stackTemplate.desired_template_revision_id);
  const targetVariablesQuery = useTemplateRevisionVariablesQuery(tenantID, targetRevision?.id ?? "");
  const partition = partitionRevisionChangeVariables(currentVariablesQuery.data ?? [], targetVariablesQuery.data ?? []);

  // Every query feeding the diff belongs here. A failed variables fetch leaves
  // data undefined, which the partition above reads as "that revision declares
  // no variables": a confident and wrong diff. Only treating it as an error
  // stops that.
  const boundary = useQueryErrorBoundary(templateRevisionsQuery.error ?? templateQuery.error ?? currentVariablesQuery.error ?? targetVariablesQuery.error);

  // useTemplateRevisionVariablesQuery keeps the previous data while it fetches
  // a new key, so after the target changes, status reads "success" while data
  // still holds the previous target's variables. Only isFetching sees that.
  // Left ungated, the notes and the posted config would come from the stale
  // target while target_template_revision_id already names the new one.
  const targetVariablesRefreshing = targetRevision !== null && targetVariablesQuery.isFetching;

  // The config sent covers the target revision's variables only, so anything
  // the new revision dropped is excluded structurally.
  const targetVariables = [...partition.added, ...partition.carried];
  // A variable the stack set while it was plain, which the target marks
  // sensitive: its value can't come along, since config may not hold it, so
  // it is called out like a dropped one, with the secret that replaces it.
  const nowSensitive = partition.carried.filter((variable) => variable.sensitive && stackTemplate.config[variable.name] != null);
  const baseValues = variableValuesFromConfig(stackTemplate.config, targetVariables);
  const variableValues: Record<string, string> = {};
  for (const variable of targetVariables) {
    variableValues[variable.name] = editedValues[variable.name] ?? baseValues[variable.name] ?? "";
  }

  const changeStackTemplateRevisionMutation = useChangeStackTemplateRevisionMutation(tenantID, stackId);
  // Read by SessionProvider's proactive re-auth timer: it defers navigating
  // away while a `[data-unsaved='true']` element is mounted, so values typed
  // here are never wiped out by a background sign-in redirect.
  const hasUnsavedValues = Object.keys(editedValues).length > 0;
  const settingsPath = stackTemplatePath(stackId, stackTemplate.id, "settings");
  const trail = <Breadcrumb label="Change revision" crumbs={[{ label: "Settings", to: settingsPath }]} current="Change revision" />;

  async function handleChangeRevision() {
    if (!targetRevision || targetVariablesRefreshing) {
      return;
    }
    setErrorMessage("");
    variableErrors.clear();
    // A value that isn't JSON is refused here, under its field, before any request.
    const encoded = configFromVariableValues(targetVariables, variableValues);
    if (Object.keys(encoded.errors).length > 0) {
      variableErrors.set(encoded.errors);
      return;
    }
    try {
      await changeStackTemplateRevisionMutation.mutateAsync({
        stackTemplateID: stackTemplate.id,
        body: {
          target_template_revision_id: targetRevision.id,
          config: encoded.config
        }
      });
      navigate(stackTemplatePath(stackId, stackTemplate.id, "runs"));
    } catch (error) {
      variableErrors.show(error);
      setErrorMessage(apiErrorMessage(error, "Request failed", fieldsShown("#/config/", targetVariables.map((variable) => variable.name))));
    }
  }

  // The target's variables query is disabled, and so pending forever, when
  // there is no candidate. Wait on it only once something is being fetched.
  // Both sides matter: gating only the target would compare the real current
  // list against an empty target and call everything carried "new"; gating
  // only the current side would call everything "dropped".
  const waitingOnCurrentVariables = currentVariablesQuery.status === "pending";
  const waitingOnTargetVariables = targetRevision !== null && targetVariablesQuery.status === "pending";

  if (templateRevisionsQuery.status === "pending" || templateQuery.status === "pending" || waitingOnCurrentVariables || waitingOnTargetVariables) {
    return (
      <section className="flex min-w-0 flex-col gap-5">
        {trail}
        <LoadingLine>Loading revisions…</LoadingLine>
      </section>
    );
  }

  if (
    templateRevisionsQuery.status === "error" ||
    templateQuery.status === "error" ||
    currentVariablesQuery.status === "error" ||
    targetVariablesQuery.status === "error"
  ) {
    if (boundary !== null) {
      return <>{boundary}</>;
    }
    return (
      <LoadError
        as="section"
        className="min-w-0 gap-5"
        lead={trail}
        error={templateRevisionsQuery.error ?? templateQuery.error ?? currentVariablesQuery.error ?? targetVariablesQuery.error}
        onRetry={() => {
          void templateRevisionsQuery.refetch();
          void templateQuery.refetch();
          void currentVariablesQuery.refetch();
          void targetVariablesQuery.refetch();
        }}
      >
        Something went wrong while loading revisions.
      </LoadError>
    );
  }

  // Settings disables the link for a template that is not active, but the
  // URL still reaches here. The server refuses the change regardless; this
  // says why instead of drawing a form for an action that cannot succeed.
  const lifecycleReason = lifecycleLockReason(stackTemplate.lifecycle, "revision");
  if (lifecycleReason) {
    return (
      <section className="flex min-w-0 flex-col gap-5">
        {trail}
        <p className="text-meta text-muted-foreground">{lifecycleReason}</p>
      </section>
    );
  }

  return (
    <section className="flex min-w-0 flex-col gap-5" data-unsaved={hasUnsavedValues ? "true" : undefined}>
      {trail}
      {candidates.length === 0 ? (
        <p className="text-meta text-muted-foreground">
          No other active revisions available.
        </p>
      ) : (
        <>
          <div className="flex max-w-140 flex-col gap-4">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="change-revision-target" className={fieldLabelClass}>
                Revision
              </Label>
              {/* SelectValue's children, not Base UI's items labels: closed, a
                  revision is one line (its subject, branch and commit), while
                  each option is two (the subject over its columns). */}
              <Select
                value={targetRevision?.id ?? null}
                onValueChange={(revisionID) => {
                  // Base UI types the value as nullable; picking can't unchoose a target.
                  if (revisionID === null) return;
                  setChosenTargetID(revisionID);
                  setEditedValues({});
                }}
              >
                <SelectTrigger id="change-revision-target" className={selectTriggerClass}>
                  <SelectValue className="min-w-0">
                    {targetRevision === null ? (
                      <span className="font-normal text-muted-foreground">Choose a revision</span>
                    ) : (
                      <>
                        <RevisionSubject subject={targetRevision.commit_subject} className="font-normal" />
                        {/* Beside a subject the branch and commit step back; alone, they are the value. */}
                        <span className={cn("flex shrink-0 items-center gap-1", targetRevision.commit_subject && "text-caption text-muted-foreground")}>
                          <GitBranch aria-hidden="true" className="size-3" />
                          {targetRevision.source_ref}
                        </span>
                        <span className={cn("shrink-0", targetRevision.commit_subject && "text-caption text-muted-foreground")}>
                          {shortCommitSHA(targetRevision.resolved_commit_sha)}
                        </span>
                      </>
                    )}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>
                  {listed.map((revision) => {
                    const current = revision.id === stackTemplate.desired_template_revision_id;
                    return (
                      // The check is on the revision the template runs, never
                      // on the one chosen: checked there, the proposed latest
                      // read as the one already running. The choice shows in
                      // the trigger, and opening the list puts it over it. The
                      // current one stays at full strength: it isn't
                      // unavailable, it is where the template is.
                      <SelectItem
                        key={revision.id}
                        value={revision.id}
                        disabled={current}
                        checked={current}
                        className={cn("py-1.5 pointer-coarse:min-h-11", current && "data-disabled:opacity-100")}
                      >
                        <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                          <RevisionSubject subject={revision.commit_subject} />
                          <RevisionColumns revision={revision} latest={revision.id === latestID} current={current} />
                        </span>
                      </SelectItem>
                    );
                  })}
                </SelectContent>
              </Select>
            </div>
            {targetVariablesRefreshing ? (
              // Inline, not the loading view: a new target is a small change to
              // a drawn view. It replaces only what would be wrong while the
              // previous target's data is still served: the notes and fields.
              <LoadingLine>Loading variables for the selected revision…</LoadingLine>
            ) : targetRevision === null ? null : (
              <>
                {/* What the change does, stated outright: the unmerged branch it
                    leaves, then to the config, new variables in muted text,
                    dropped ones in warning, since their values will be lost. */}
                {(leavesBranch || partition.added.length > 0 || partition.removed.length > 0 || nowSensitive.length > 0) && (
                  <ul className="flex flex-col gap-1 text-meta">
                    {leavesBranch && (
                      <li className="text-warning wrap-anywhere">
                        Moving to <span className="font-mono">{targetRevision.source_ref}</span> may drop changes made on{" "}
                        <span className="font-mono">{installed.source_ref}</span>.
                      </li>
                    )}
                    {partition.added.map((variable) => (
                      <li key={`added-${variable.name}`} className="text-muted-foreground wrap-anywhere">
                        <span className="font-mono text-code-foreground">{variable.name}</span> is new in this revision.
                      </li>
                    ))}
                    {partition.removed.map((variable) => (
                      <li key={`removed-${variable.name}`} className="text-warning wrap-anywhere">
                        <span className="font-mono">{variable.name}</span> is no longer used and will be dropped.
                      </li>
                    ))}
                    {nowSensitive.map((variable) => (
                      <li key={`now-sensitive-${variable.name}`} className="text-warning wrap-anywhere">
                        <span className="font-mono">{variable.name}</span> is now sensitive, so its value won't carry over. Set it as the secret{" "}
                        <span className="font-mono">{`TF_VAR_${variable.name}`}</span>.
                      </li>
                    ))}
                  </ul>
                )}
                <VariableFields
                  variables={targetVariables}
                  variableValues={variableValues}
                  onVariableValueChange={(name, value) => {
                    setEditedValues((current) => ({ ...current, [name]: value }));
                    variableErrors.clear(name);
                  }}
                  emptyMessage="This revision declares no variables."
                  errors={variableErrors.errors}
                  secrets={{ canSet: canSetSecrets, environmentPath: stackTemplatePath(stackId, stackTemplate.id, "environment") }}
                />
              </>
            )}
          </div>
          {errorMessage && <ErrorLine>{errorMessage}</ErrorLine>}
          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              className={cn(buttonClass("primary"), "pointer-coarse:h-11")}
              disabled={targetRevision === null || targetVariablesRefreshing || changeStackTemplateRevisionMutation.isPending}
              onClick={() => void handleChangeRevision()}
            >
              <BusyIcon busy={changeStackTemplateRevisionMutation.isPending} icon={RefreshCw} />
              Change revision
            </button>
            <Link to={settingsPath} className={cn(buttonClass("outline"), "pointer-coarse:h-11")}>
              Cancel
            </Link>
          </div>
        </>
      )}
    </section>
  );
}
