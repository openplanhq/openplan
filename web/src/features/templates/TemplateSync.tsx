import { useEffect, useState } from "react";
import type { ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Check, LoaderCircle, Minus, RefreshCw } from "lucide-react";
import { isSyncSettled } from "../../api/polling";
import { apiErrorMessage } from "../../api/problems";
import { queryKeys } from "../../api/queryKeys";
import { useSyncTemplateMutation, useTemplateQuery } from "../../api/queries";
import type { Template, TemplateLatestSync } from "../../api/types";
import RequireCapability from "../../auth/RequireCapability";
import { useTenantID } from "../../auth/useTenantID";
import { buttonClass } from "../../shared/buttonClass";
import ErrorPanel from "../../shared/ErrorPanel";
import ExternalLink from "../../shared/ExternalLink";
import StatusLabel from "../../shared/StatusLabel";
import TimeSince from "../../shared/TimeSince";
import BusyIcon from "../../shared/BusyIcon";
import RevisionSubject from "./RevisionSubject";
import { syncFailureWords } from "./syncFailure";
import { commitURL } from "./templateLinks";
import { shortCommitSHA } from "./templateWorkflow";

// Sync asks the server to read the template's ref again, so a branch it
// tracks picks up a new commit.
//
// It hands the page two pieces (children): the button, a small subtle one
// the page puts at the right of its header, and the outcome, which the page
// puts in its card under the description. Once pressed, Sync follows the
// template's latest_sync until it settles, and the outcome says what
// happened: the commit it synced, or the commit the template is up to date at
// when nothing was new, each with the commit's subject where it is known; or,
// in an ErrorPanel, that it failed: headed by its cause and followed by the next
// step where the sync named one, the server's words behind Show details. The
// server says which it was (synced or up_to_date): a commit that leaves the
// template as it was is up to date too.
//
// Until Sync is pressed, the panel shows the template's latest sync from the
// list, whoever started it: an outcome as it stands, and a sync still running
// (started elsewhere, or before a reload) followed until it settles. For a
// template with no revision yet, that first sync says why nothing can be
// installed (still syncing, failed, stalled).
//
// Each outcome says when it happened: one read on a later day is not news,
// and a stalled sync is told from a slow one by when it started.
//
// Sync is hidden rather than disabled for people who cannot publish: the
// POST would be refused, so there is nothing anyone could do to make it
// work. They still see the latest sync's outcome. The page puts the
// template's other actions (Delete, Change ref) just before it.
//
// The page mounts one per template (key), so a sync never follows the person
// to another template.
export default function TemplateSync({
  template,
  children
}: {
  template: Template;
  children: (sync: { button: ReactNode; outcome: ReactNode }) => ReactNode;
}) {
  const tenantID = useTenantID();
  const queryClient = useQueryClient();
  const syncTemplateMutation = useSyncTemplateMutation(tenantID);
  // Read once, at mount: once the first sync lands a revision the panel
  // keeps this component, and its outcome stays in view.
  const [unsynced] = useState(template.latest_template_revision_id === "");
  // Whether a running sync is being followed; the template query stays off
  // until then, so a settled outcome costs no request.
  const [following, setFollowing] = useState(template.latest_sync?.status === "syncing");
  // Once Sync is pressed, the outcome shown is that sync's alone.
  const [pressed, setPressed] = useState(false);
  const [requestError, setRequestError] = useState("");
  // Changing the template's ref (Change ref) queues a sync of the new ref:
  // follow it as a pressed Sync is followed.
  const [followedRef, setFollowedRef] = useState(template.source_ref);
  if (followedRef !== template.source_ref) {
    setFollowedRef(template.source_ref);
    setRequestError("");
    setPressed(true);
    setFollowing(true);
  }
  const templateQuery = useTemplateQuery(tenantID, following ? template.id : "");

  // Until the first read answers, the list's copy of the template says where
  // its sync stood, so a failed first sync never flashes "syncing".
  // The template as last read: the followed copy while a sync is followed,
  // so its latest commit and subject are the sync's own as soon as it lands.
  const shown = following ? (templateQuery.data ?? template) : template;
  const sync = following ? shown.latest_sync : pressed ? null : template.latest_sync;
  const status = sync?.status ?? null;
  const settled = status !== null && isSyncSettled(status);
  // React Query keeps the last syncing data through a failing poll, so
  // without this the flow would read as busy forever.
  const pollError = following && templateQuery.isError ? apiErrorMessage(templateQuery.error, "Request failed") : "";
  const syncing = syncTemplateMutation.isPending || (following && !settled && pollError === "");
  const completed = status === "synced" || status === "up_to_date";
  const somethingNew = status === "synced";
  const otherRef = sync && sync.source_ref !== template.source_ref ? sync.source_ref : null;
  // The commit a completed sync read, new or not; the server records it on
  // both.
  const found = sync?.resolved_commit_sha ?? "";
  // Stalled is a failure too: the sync did not finish, and pressing Sync
  // again is the way on.
  const failed = settled && !completed;
  // A stalled sync has no words of its own, and a failure may come without
  // any: the headline says it, so the details are left out rather than
  // repeating it under itself.
  const stalled = status === "stalled";
  const errorMessage = requestError || pollError || (failed ? (sync?.error_summary ?? "") : "");
  const showError = !syncing && (errorMessage !== "" || failed);
  // A poll that fails says nothing about the sync itself, which may still
  // finish.
  const unchecked = requestError === "" && pollError !== "";
  const words = failed && !unchecked && requestError === "" && sync ? syncFailureWords(template, sync, "sync") : null;
  // A refused request or a lost poll has no sync to date.
  const when = requestError !== "" || pollError !== "" ? null : syncTime(sync);

  useEffect(() => {
    // An outcome already in when the panel opened changed nothing since the
    // list and the revisions were read.
    if (!following || !somethingNew) {
      return;
    }
    // The sync wrote a revision, which may rename the template: refetch the
    // list and the template's revisions.
    void queryClient.invalidateQueries({ queryKey: queryKeys.templates(tenantID), exact: true });
    void queryClient.invalidateQueries({ queryKey: queryKeys.templateRevisions(tenantID, template.id) });
  }, [following, somethingNew, template.id, queryClient]);

  async function handleSync() {
    if (syncing) {
      return;
    }
    setRequestError("");
    // Drop any earlier outcome, so this one follows its own sync.
    setPressed(true);
    setFollowing(false);
    try {
      await syncTemplateMutation.mutateAsync(template.id);
      setFollowing(true);
    } catch (error) {
      setRequestError(apiErrorMessage(error, "Request failed"));
    }
  }

  // While a sync runs Sync stays focusable, marked aria-disabled, and
  // ignores presses: disabling it would drop a keyboard user's focus.
  const button = (
    <RequireCapability capability="can_manage_templates">
      <button type="button" className={buttonClass("subtle", "sm")} aria-disabled={syncing ? "true" : undefined} onClick={() => void handleSync()}>
        <BusyIcon busy={syncing} icon={RefreshCw} strokeWidth={2.42} className="size-3.25" />
        Sync
      </button>
    </RequireCapability>
  );

  // One place for every outcome, under the template's description and tags.
  // The status region is mounted empty, so its words are announced when they
  // arrive; its negative margin cancels the card's gap while it is empty.
  const outcome = (
    <>
      <div className="-mt-5 flex flex-col" role="status" aria-live="polite">
        {syncing ? (
          <p className="mt-5">
            <StatusLabel icon={LoaderCircle} tone="settled" className="text-meta">
              <span>
                syncing
                <When at={when} />
              </span>
            </StatusLabel>
          </p>
        ) : completed ? (
          <p className="mt-5">
            <StatusLabel icon={Check} tone="settled" className="text-meta">
              {/* One run of text, so the time follows the words at a space,
                  not at the label's wider icon gap. */}
              <span>
                {/* A sync of another branch registered into the template
                    (#747) names it, so it never reads as the template's own. */}
                {otherRef && !somethingNew ? (
                  <>
                    <span className="font-mono text-foreground">{otherRef}</span> up to date
                  </>
                ) : (
                  <>
                    {somethingNew ? "synced commit" : "up to date at commit"}{" "}
                    {/* The words before it say what it is, so no term. */}
                    <ExternalLink href={commitURL({ ...template, resolved_commit_sha: found })} site="GitHub" className="text-meta">
                      {shortCommitSHA(found)}
                    </ExternalLink>
                    {otherRef && (
                      <>
                        {" "}
                        from <span className="font-mono text-foreground">{otherRef}</span>
                      </>
                    )}
                    {/* The subject is the template's latest commit's, so only that commit gets it. */}
                    {found === shown.latest_commit_sha && <Subject text={shown.latest_commit_subject} />}
                  </>
                )}
                <When at={when} />
              </span>
            </StatusLabel>
          </p>
        ) : unsynced && !showError ? (
          // No sync to speak of (none requested, or one that ended without
          // a revision): the template simply has nothing to install yet.
          <p className="mt-5">
            <StatusLabel icon={Minus} tone="idle" className="text-meta">
              no revision
            </StatusLabel>
          </p>
        ) : null}
      </div>
      {showError && (
        <ErrorPanel
          title={
            unchecked ? (
              "Could not check on this sync"
            ) : (
              <>
                {/* Another branch's sync names it, so it never reads as the
                    template's own; a cause names the ref itself. */}
                {words ? words.cause : otherRef ? `Sync of ${otherRef} ${stalled ? "stalled" : "failed"}` : stalled ? "Sync stalled" : "Sync failed"}
                <When at={when} />
              </>
            )
          }
          details={errorMessage}
          detailsCollapsed={words !== null}
        >
          {unchecked ? (
            "It may still finish. Reload the page to see what it registered."
          ) : words ? (
            words.next
          ) : stalled || (unsynced && failed) ? (
            // What the failure leaves behind; for a stall, also the way on:
            // nothing broke that a person must fix first, so syncing again is
            // it. Only people who can press Sync are told to.
            <>
              {unsynced ? "No revision yet, so stacks can't add this template." : "It didn't finish."}
              {stalled && <RequireCapability capability="can_manage_templates"> Sync again.</RequireCapability>}
            </>
          ) : undefined}
        </ErrorPanel>
      )}
    </>
  );

  return children({ button, outcome });
}

// A commit's subject after its SHA, " · Add the network", cut to the line as
// the Revisions tab cuts it (whole on hover), so a long merge subject never
// pushes the time onto a second line; nothing for a commit whose subject
// isn't known.
function Subject({ text }: { text: string }) {
  if (text === "") {
    return null;
  }
  return (
    <>
      {" · "}
      <RevisionSubject subject={text} className="inline-block max-w-120 align-bottom text-meta font-normal" />
    </>
  );
}

interface SyncTime {
  at: string;
  started: boolean;
  /** The card's first word for the time. */
  event: "Started" | "Failed" | "Synced";
}

// When a sync ended; for one still running, or stalled, when it started,
// since it has not ended.
function syncTime(sync: TemplateLatestSync | null | undefined): SyncTime | null {
  if (!sync) {
    return null;
  }
  if (sync.status === "syncing" || sync.status === "stalled") {
    return sync.requested_at ? { at: sync.requested_at, started: true, event: "Started" } : null;
  }
  return sync.completed_at ? { at: sync.completed_at, started: false, event: sync.status === "synced" || sync.status === "up_to_date" ? "Synced" : "Failed" } : null;
}

// The time after an outcome's words, " · 6 minutes ago", muted and at weight
// 400 whatever the words around it. It sits inside the outcome line's or the
// failure panel's live region, and it ticks: aria-live="off" keeps each tick
// from reading the whole outcome out again.
function When({ at }: { at: SyncTime | null }) {
  if (at === null) {
    return null;
  }
  return (
    <span aria-live="off" className="font-normal text-muted-foreground">
      {" · "}
      {at.started && "started "}
      <TimeSince at={at.at} event={at.event} />
    </span>
  );
}
