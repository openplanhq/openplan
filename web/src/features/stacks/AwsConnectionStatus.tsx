import { Check, ChevronDown, ChevronRight, Copy, ExternalLink, Hourglass, Info, KeyRound, LoaderCircle, Unplug } from "lucide-react";
import { useEffect, useId, useRef, useState } from "react";
import type { ReactNode, RefObject } from "react";
import { Link } from "react-router";
import { TableCell, TableRow } from "@/components/ui/table";
import { useAwsConnectionWrites } from "../../api/queries";
import { ApiRequestError } from "../../api/client";
import { apiErrorMessage, isProblem } from "../../api/problems";
import { problemTypes } from "../../api/types";
import type { AWSConnection, CredentialMetadata, CredentialOwner } from "../../api/types";
import { useAuth } from "../../auth/AuthContext";
import { useTenantID } from "../../auth/useTenantID";
import { Breakable, piecesAfter } from "../../shared/breakAfter";
import BusyIcon from "../../shared/BusyIcon";
import { buttonClass } from "../../shared/buttonClass";
import Code from "../../shared/Code";
import DataTable, { metaCellClass } from "../../shared/DataTable";
import { Detail, DetailList } from "../../shared/DetailList";
import { DOCS } from "../../shared/docs";
import ErrorLine from "../../shared/ErrorLine";
import InlineConfirm from "../../shared/InlineConfirm";
import Separator from "../../shared/Separator";
import StatusLabel from "../../shared/StatusLabel";
import TimeSince from "../../shared/TimeSince";
import { cn } from "@/lib/utils";

// A stack's or one template's AWS connection, once it has started: waiting
// for someone to create its roles in AWS, then connected. openplan can't see
// AWS, so "connected" is only ever what a person said; until then the page
// says who is finishing it and since when, and what to do when AWS refuses.

// Where setting AWS up by hand is written down.
export const BY_HAND_DOCS = `${DOCS}/workload-identity.md#set-up-aws-by-hand`;

const ACCESS_KEY = "AWS_ACCESS_KEY_ID";
const PROVIDER_AUTH = "OPENPLAN_AWS_PROVIDER_AUTH";
const PLAN_ROLE = "OPENPLAN_AWS_PLAN_ROLE_ARN";
const APPLY_ROLE = "OPENPLAN_AWS_APPLY_ROLE_ARN";
const RUN_ROLE = "OPENPLAN_AWS_RUN_ROLE_ARN";
const AUDIENCE = "OPENPLAN_AWS_WORKLOAD_IDENTITY_AUDIENCE";
// The audience a connection's roles trust: Connect AWS always uses AWS's default.
const DEFAULT_AUDIENCE = "sts.amazonaws.com";

/** What an Environment does to AWS sign-in, read from the entries it lists. */
export interface EnvironmentAWS {
  /** Static keys: they win over any role. */
  keys: boolean;
  /** The role ARNs it sets, which win over the roles of a connection beneath it. */
  roles: string[];
  /** The roles it signs in with by itself, when it turns AWS sign-in on. */
  handSet: { plan?: CredentialMetadata; apply?: CredentialMetadata } | null;
  /** It sets OPENPLAN_AWS_PROVIDER_AUTH to anything but true (a secret
      counts, since its value never comes back): runs then don't sign in. */
  off: CredentialMetadata | null;
  /** It asks AWS for an audience other than the one the roles trust. */
  audience: boolean;
}

// A connection sits beneath its scope's Environment, so the Environment's
// entries win: static keys over any role, and a role ARN set by hand over
// the connection's roles, the run role (both phases) as much as a phase's
// own (bdbb6ff). A template's Environment sits above its stack's connection
// too; the stack's Environment sits beneath a template's connection, so
// only its keys win there. The same layers decide whether sign-in is on and
// which audience a run asks AWS for, so an Environment above a connection
// can turn it off, or break it with another audience.
export function environmentAWS(credentials: CredentialMetadata[]): EnvironmentAWS {
  const byName = new Map(credentials.map((credential) => [credential.name, credential]));
  const auth = byName.get(PROVIDER_AUTH);
  // A secret's value never comes back, so a sensitive switch counts as on.
  const on = auth !== undefined && (auth.sensitive || auth.value === "true");
  const plan = byName.get(PLAN_ROLE) ?? byName.get(RUN_ROLE);
  const apply = byName.get(APPLY_ROLE) ?? byName.get(RUN_ROLE);
  return {
    keys: byName.has(ACCESS_KEY),
    roles: [PLAN_ROLE, APPLY_ROLE, RUN_ROLE].filter((name) => byName.has(name)),
    handSet: on && (plan || apply) ? { plan, apply } : null,
    off: auth !== undefined && auth.value !== "true" ? auth : null,
    audience: byName.has(AUDIENCE) && byName.get(AUDIENCE)?.value !== DEFAULT_AUDIENCE
  };
}

/**
 * What a template's runs still use of its stack's Environment: not a name the
 * template sets too, nor a role where the template's own covers its phases.
 */
export function notReplaced(stackEnvironment: CredentialMetadata[], templateEnvironment: CredentialMetadata[]): CredentialMetadata[] {
  const replaced = new Set(templateEnvironment.map((credential) => credential.name));
  if (replaced.has(RUN_ROLE)) {
    replaced.add(PLAN_ROLE).add(APPLY_ROLE);
  } else if (replaced.has(PLAN_ROLE) && replaced.has(APPLY_ROLE)) {
    replaced.add(RUN_ROLE);
  }
  return stackEnvironment.filter((credential) => !replaced.has(credential.name));
}

/** Where one phase of a template's runs signs in to AWS from. */
export type PhaseSignIn =
  /** Static keys, from the template's Environment or the stack's: they win over any role. */
  | { by: "key"; from: "stack" | "template" }
  /** A role, from a connection or an Environment, with its account when the page can tell it. */
  | { by: "role"; from: "stack" | "template"; set: "connection" | "environment"; account?: string }
  /** Sign-in is off: runs don't sign in to AWS. */
  | { by: "nothing" }
  /** Sign-in is on but runs can't sign in: no role, a switch neither true nor
      false (the run fails), or a connection's role asked for an audience it
      doesn't trust. */
  | { by: "error" };

/** What a template's runs are made of, lowest first, as the runner lays them on. */
export interface SignInLayers {
  stackConnection: AWSConnection | null;
  stackEnvironment: CredentialMetadata[];
  templateConnection: AWSConnection | null;
  templateEnvironment: CredentialMetadata[];
}

// One name as the layers leave it: its value, whether it's a secret, which
// layer set it, and the connection when one did.
interface Layered {
  value: string;
  sensitive: boolean;
  from: "stack" | "template";
  connection?: AWSConnection;
}

/**
 * How each phase of a template's runs signs in to AWS, as the runner works
 * it out (resolveCredentialEnvironment, then AWSRoleFor): the stack's
 * connection, the stack's Environment, the template's connection and the
 * template's Environment, each laid over the one before, name by name; a
 * run role set by hand first clears the phase roles beneath it, whatever
 * brought them. A key, from either Environment, wins over the role, but not
 * over a switch or a missing role that fails the run first.
 */
export function templateSignIn({ stackConnection, stackEnvironment, templateConnection, templateEnvironment }: SignInLayers): { plan: PhaseSignIn; apply: PhaseSignIn } {
  const keyFrom = templateEnvironment.some((credential) => credential.name === ACCESS_KEY) ? "template" : stackEnvironment.some((credential) => credential.name === ACCESS_KEY) ? "stack" : null;
  const key = keyFrom ? ({ by: "key", from: keyFrom } as const) : null;
  const run = new Map<string, Layered>();
  const lay = (from: Layered["from"], connection: AWSConnection | null, environment: CredentialMetadata[]) => {
    // A waiting connection puts nothing in: nobody has said its roles exist.
    if (connection?.status === "connected") {
      for (const [name, value] of [
        [PROVIDER_AUTH, "true"],
        [PLAN_ROLE, connection.plan_role_arn],
        [APPLY_ROLE, connection.apply_role_arn],
        [AUDIENCE, DEFAULT_AUDIENCE]
      ]) {
        run.set(name, { value, sensitive: false, from, connection });
      }
    }
    if (environment.some((credential) => credential.name === RUN_ROLE)) {
      run.delete(PLAN_ROLE);
      run.delete(APPLY_ROLE);
    }
    for (const credential of environment) {
      run.set(credential.name, { value: credential.value ?? "", sensitive: credential.sensitive, from });
    }
  };
  lay("stack", stackConnection, stackEnvironment);
  lay("template", templateConnection, templateEnvironment);
  return { plan: phaseSignIn(run, PLAN_ROLE, key), apply: phaseSignIn(run, APPLY_ROLE, key) };
}

// The runner works out the role before it runs, keys or not, so a switch it
// can't read or a phase with no role fails the run even with a key there.
// Past that, a key wins over the role.
function phaseSignIn(run: Map<string, Layered>, phaseRole: string, key: PhaseSignIn | null): PhaseSignIn {
  const auth = run.get(PROVIDER_AUTH);
  // Empty or false is off and true is on; anything else fails the run. A
  // secret's value never comes back, so a secret switch counts as on.
  if (!auth || (!auth.sensitive && (auth.value === "" || auth.value === "false"))) {
    return key ?? { by: "nothing" };
  }
  if (!auth.sensitive && auth.value !== "true") {
    return { by: "error" };
  }
  // The phase's own role, else the run role; an empty one is none.
  const role = [run.get(phaseRole), run.get(RUN_ROLE)].find((entry) => entry && (entry.sensitive || entry.value !== ""));
  if (!role) {
    return { by: "error" };
  }
  if (key) {
    return key;
  }
  if (role.connection) {
    // A connection's roles trust AWS's default audience only; an empty
    // audience is the default. A secret one can't be read, so it counts as
    // another, as the page's note says.
    const audience = run.get(AUDIENCE);
    if (audience && (audience.sensitive || (audience.value !== "" && audience.value !== DEFAULT_AUDIENCE))) {
      return { by: "error" };
    }
    return { by: "role", from: role.from, set: "connection", account: role.connection.account_id };
  }
  // A role set by hand may trust any audience, so the page can't judge it.
  return { by: "role", from: role.from, set: "environment", account: role.sensitive ? undefined : roleAccount(role.value) };
}

/** The account in an IAM role's ARN, "arn:aws:iam::123456789012:role/name". */
function roleAccount(arn: string): string | undefined {
  return /^arn:aws[\w-]*:iam::(\d{12}):role\//.exec(arn)?.[1];
}

/** What an empty place says to someone who can't connect it: who can, not what to do. */
export function viewerDescription(stackName: string): string {
  return `Someone who manages ${stackName}'s credentials can connect it, so its plans sign in to AWS with a read role and its applies with a write role.`;
}

/** A policy as IAM lists it: the end of its ARN, "ReadOnlyAccess". */
export function policyName(arn: string): string {
  return arn.slice(arn.lastIndexOf("/") + 1);
}

/** An account as AWS's account menu shows it: 1234-5678-9012. */
export function dashedAccount(account: string): string {
  return account.replace(/^(\d{4})(\d{4})(\d{4})$/, "$1-$2-$3");
}

/** An issuer as IAM names its identity provider: without its scheme. */
export function issuerHost(issuer: string): string {
  return issuer.replace(/^https?:\/\//, "");
}

/** Names joined as a sentence lists them: "A", "A and B", "A, B and C". */
export function listed(names: ReactNode[]): ReactNode {
  return names.map((name, index) => (
    <span key={index}>
      {index > 0 && (index === names.length - 1 ? " and " : ", ")}
      {name}
    </span>
  ));
}

/** The issuer a waiting connection's link sends AWS, read back from the link itself. */
function linkIssuer(link: string): string {
  const query = link.split("#")[1]?.split("?")[1] ?? "";
  return new URLSearchParams(query).get("param_IssuerURL") ?? "";
}

/** One fact the screen can't show by itself, after an info icon. */
export function InfoNote({ className, children }: { className?: string; children: ReactNode }) {
  return (
    <p className={cn("flex gap-1.5 text-meta text-muted-foreground", className)}>
      <Info aria-hidden="true" strokeWidth={2.25} className="h-lh w-3.5 shrink-0" />
      <span>{children}</span>
    </p>
  );
}

// How long Copy link shows its check, as CopyButton does.
const COPIED_MS = 1500;

/**
 * Handing the connection's link to AWS: opening it in a new tab, or copying
 * it for someone else. It is held above the form and the waiting view, since
 * the form starts the hand-off and the waiting view, which replaces it, is
 * where its outcome shows (Open AWS again, Copy link's check).
 */
export function useHandoff() {
  const [opened, setOpened] = useState(false);
  const [blocked, setBlocked] = useState(false);
  const [copies, setCopies] = useState(0);
  const [copyFailed, setCopyFailed] = useState(false);
  const markOpened = () => {
    setOpened(true);
    setBlocked(false);
  };
  return {
    opened,
    /** The browser kept the new tab from opening. */
    blocked,
    copies,
    copyFailed,
    canCopy: Boolean(navigator.clipboard),
    /** Opens the link in a new tab; a browser that blocks it leaves the label at "Open AWS". */
    open(link: string) {
      const tab = window.open(link, "_blank");
      if (!tab) {
        setBlocked(true);
        return;
      }
      // AWS's page gets no handle back on openplan's.
      tab.opener = null;
      markOpened();
    },
    markOpened,
    copy: (link: string) =>
      navigator.clipboard.writeText(link).then(
        () => {
          setCopies((count) => count + 1);
          setCopyFailed(false);
        },
        () => setCopyFailed(true)
      )
  };
}

/** What a write that lost to someone else's found. */
export type Race = "confirmed" | "cancelled" | "connected";

/**
 * Whether a write lost to someone else's: a start that found the scope
 * connected, a confirm that found the start cancelled, a Cancel that found
 * it confirmed. The write's own re-read then shows what is there; null for
 * any other failure.
 */
export function raceOf(write: "start" | "confirm" | "cancel", error: unknown): Race | null {
  if (write === "confirm") {
    return error instanceof ApiRequestError && error.status === 404 ? "cancelled" : null;
  }
  if (!isProblem(error, problemTypes.awsConnectionExists)) {
    return null;
  }
  return write === "cancel" ? "confirmed" : "connected";
}

/**
 * Where a lost race is said: mounted, empty, before anything happens, so a
 * screen reader announces the line when it fills, wherever focus went. It
 * names who won from the connection the re-read brought, once it has.
 */
export function RaceNotice({ race, connection }: { race: Race | null; connection: AWSConnection | null | undefined }) {
  const winner = connection?.status === "connected" ? connection.connected_by_display_name : null;
  const words =
    race === "cancelled"
      ? "It was cancelled meanwhile, so nothing was confirmed."
      : race === "confirmed"
        ? `${winner ?? "Someone"} confirmed it meanwhile, so it's connected and nothing was removed.`
        : race === "connected"
          ? `${winner ?? "Someone"} connected it meanwhile, so nothing was started.`
          : null;
  return <div role="status">{words && <InfoNote className="pb-5">{words}</InfoNote>}</div>;
}

export type Handoff = ReturnType<typeof useHandoff>;

/**
 * What a Cloud credentials place keeps around its connection: whether the
 * form is open, whether focus follows a change, and the hand-off. The form
 * closes once a connection exists, so coming back to none (a cancel, a
 * disconnect) shows the place, not the form.
 */
export function useConnectFlow(connection: AWSConnection | null | undefined) {
  const handoff = useHandoff();
  const [connecting, setConnecting] = useState(false);
  // Set once the person changes something here, so the view that follows
  // takes focus rather than leave it on a button that went away.
  const [moved, setMoved] = useState(false);
  // What a write that lost to someone else's found; gone at the next change.
  const [race, setRace] = useState<Race | null>(null);
  if (connection && connecting) {
    setConnecting(false);
  }
  const markMoved = () => {
    setMoved(true);
    setRace(null);
  };
  return {
    handoff,
    connecting,
    moved,
    race,
    lostRace: setRace,
    markMoved,
    connect: () => {
      markMoved();
      setConnecting(true);
    },
    cancel: () => setConnecting(false)
  };
}

/** A ref that takes focus when its element mounts, if asked to then. */
export function useFocusOnMount<T extends HTMLElement>(focus: boolean): RefObject<T | null> {
  const ref = useRef<T>(null);
  const focusAtMount = useRef(focus);
  useEffect(() => {
    if (focusAtMount.current) {
      ref.current?.focus();
    }
  }, []);
  return ref;
}

interface StatusProps {
  owner: CredentialOwner;
  connection: AWSConnection;
  /** What is connected, as the question to disconnect names it: "Payments". */
  name: string;
  /** Who signs in with the roles: "Every template in Payments". */
  who: string;
  canManage: boolean;
  handoff: Handoff;
  /** What the scope's Environment sets that wins over the roles. */
  notes?: ReactNode;
  /** Whether the view takes focus when it appears, after a change made here. */
  focusOnMount: boolean;
  /** Called as the person changes the connection, before the answer. */
  onChange: () => void;
  /** Says what a write that lost to someone else's found. */
  onRace: (race: Race) => void;
  /** What runs sign in with once this connection is gone, when not nothing: "Payments's roles". */
  fallback?: string;
  /** 3 under a panel's own title: a template's tab, or the stack's Cloud credentials. */
  headingLevel?: 2 | 3;
  /** What follows the connected view: which templates sign in with it. */
  children?: ReactNode;
}

export default function AwsConnectionStatus(props: StatusProps) {
  return props.connection.status === "waiting" ? <Waiting {...props} /> : <Connected {...props} />;
}

function Waiting({ owner, connection, who, canManage, handoff, focusOnMount, onChange, onRace, headingLevel = 2 }: StatusProps) {
  const Heading = headingLevel === 3 ? "h3" : "h2";
  const { me } = useAuth();
  const tenantID = useTenantID();
  const { start, confirm, cancel } = useAwsConnectionWrites(tenantID, owner);
  const headingRef = useFocusOnMount<HTMLHeadingElement>(focusOnMount);
  const mine = connection.started_by === me?.sub;
  const link = connection.quick_create_url ?? "";
  // A write that lost to someone else's is said in the page's notice, over
  // what its re-read shows; any other refusal is said here.
  const writes = [
    { mutation: confirm, write: "confirm" },
    { mutation: cancel, write: "cancel" },
    { mutation: start, write: "start" }
  ] as const;
  const refused = writes.find(({ mutation, write }) => mutation.isError && raceOf(write, mutation.error) === null)?.mutation.error;
  // One write at a time: while any is at work, the others hold, so a
  // Cancel can't cross a confirmation on its way.
  const busy = writes.some(({ mutation }) => mutation.isPending);
  const run = (write: "confirm" | "cancel" | "start", send: () => Promise<unknown>) => {
    if (busy) return;
    onChange();
    send().catch((error: unknown) => {
      const race = raceOf(write, error);
      if (race) onRace(race);
    });
  };
  const held = busy ? "true" : undefined;

  return (
    <section aria-labelledby={`${owner.id}-aws`} className="flex flex-col gap-6">
      <div className="flex flex-col gap-1.5">
        <Heading id={`${owner.id}-aws`} ref={headingRef} tabIndex={-1} className="text-section-title outline-none">
          {canManage ? "Finish in AWS" : "AWS"}
        </Heading>
        <p className="flex flex-wrap items-baseline gap-x-2 text-meta text-muted-foreground">
          <StatusLabel icon={Hourglass} tone="attention" strong>
            {mine ? "waiting for you to finish in AWS" : `waiting for ${connection.started_by_display_name} to finish in AWS`}
          </StatusLabel>
          <Separator />
          <span>
            started <TimeSince at={connection.started_at} event="Started" />
          </span>
        </p>
      </div>
      {mine && canManage ? (
        <FinishSteps account={connection.account_id} />
      ) : (
        <div className="flex flex-col gap-4">
          <ConnectionFacts connection={connection} who={who} />
          <p className="text-meta text-muted-foreground">Runs sign in with these roles only once the roles are created.</p>
        </div>
      )}
      {canManage && (
        <>
          <div className="flex flex-col gap-3">
            <div className="flex flex-wrap items-center gap-2">
              <button
                type="button"
                className={buttonClass("primary", "lg")}
                aria-disabled={held}
                onClick={() => run("confirm", () => confirm.mutateAsync())}
              >
                <BusyIcon busy={confirm.isPending} icon={Check} />
                The roles are created
              </button>
              {link && (
                <a href={link} target="_blank" rel="noreferrer" className={buttonClass("outline", "lg")} onClick={handoff.markOpened}>
                  {handoff.opened ? "Open AWS again" : "Open AWS"}
                  <ExternalLink data-icon="inline-end" aria-hidden="true" />
                  <span className="sr-only"> (opens in a new tab)</span>
                </a>
              )}
              {link && <CopyLinkButton link={link} handoff={handoff} />}
              {/* Someone else's waiting connection too: the owner decided
                  it asks nothing (2026-12-11). */}
              {/* Cancels only while it waits: one confirmed meanwhile stays. */}
              <button
                type="button"
                className={cn(buttonClass("subtle", "lg"), "text-foreground")}
                aria-disabled={held}
                onClick={() => run("cancel", () => cancel.mutateAsync())}
              >
                <BusyIcon busy={cancel.isPending} />
                Cancel
              </button>
            </div>
            {refused !== undefined && <ErrorLine>{apiErrorMessage(refused, "Something went wrong. Try again.")}</ErrorLine>}
            {handoff.blocked && <InfoNote>Your browser blocked the AWS tab. Open AWS opens it from here.</InfoNote>}
            {handoff.copyFailed && <ErrorLine>Your browser didn't let openplan copy the link. Copy the address of Open AWS instead.</ErrorLine>}
          </div>
          <FailedInAWS
            connection={connection}
            issuer={issuerHost(linkIssuer(link))}
            canCopy={handoff.canCopy}
            held={busy}
            opening={start.isPending}
            onOpenUnregistered={() =>
              run("start", async () => {
                const started = await start.mutateAsync({
                  account_id: connection.account_id,
                  plan_policy_arns: connection.plan_policy_arns,
                  apply_policy_arns: connection.apply_policy_arns,
                  create_identity_provider: false
                });
                if (started.quick_create_url) handoff.open(started.quick_create_url);
              })
            }
          />
        </>
      )}
    </section>
  );
}

/** What the person who opened AWS does there, then here. */
function FinishSteps({ account }: { account: string }) {
  const steps: ReactNode[] = [
    <>In the AWS tab, check the account menu shows {dashedAccount(account)}, then tick the box under Capabilities and click Create stack.</>,
    <>
      Wait for <Code>CREATE_COMPLETE</Code>, about a minute.
    </>,
    <>Come back and tell openplan the roles are there.</>
  ];
  return (
    <ol className="flex max-w-155 flex-col gap-3.5">
      {steps.map((step, index) => (
        <li key={index} className="flex gap-3 text-body">
          <span aria-hidden="true" className="mt-0.5 flex size-5.5 shrink-0 items-center justify-center rounded-full border text-meta font-medium text-muted-foreground">
            {index + 1}
          </span>
          <span>{step}</span>
        </li>
      ))}
    </ol>
  );
}

/** Copies a waiting connection's link, its icon a check for a moment after a copy made here or in the form. */
function CopyLinkButton({ link, handoff }: { link: string; handoff: Handoff }) {
  const [shownFor, setShownFor] = useState(0);
  useEffect(() => {
    if (handoff.copies === 0) return;
    setShownFor(handoff.copies);
    const timer = setTimeout(() => setShownFor(0), COPIED_MS);
    return () => clearTimeout(timer);
  }, [handoff.copies]);

  // Without a clipboard (plain http) there is no button: the link is there to copy from.
  if (!handoff.canCopy) {
    return null;
  }
  const Icon = shownFor === 0 ? Copy : Check;
  return (
    <>
      <button type="button" className={buttonClass("outline", "lg")} onClick={() => void handoff.copy(link)}>
        <Icon data-icon="inline-start" aria-hidden="true" />
        Copy link
      </button>
      <span role="status" className="sr-only">
        {shownFor === 0 ? "" : "Copied"}
      </span>
    </>
  );
}

/**
 * What AWS says when its stack fails, and what to do about each, folded away
 * until asked for (the owner's pick, 2026-12-11). Every one leaves a failed
 * stack under the name the link reuses, so each says to delete it first.
 */
function FailedInAWS({
  connection,
  issuer,
  canCopy,
  held,
  opening,
  onOpenUnregistered
}: {
  connection: AWSConnection;
  issuer: string;
  canCopy: boolean;
  /** Another write is at work: this one waits. */
  held: boolean;
  /** This one is at work. */
  opening: boolean;
  onOpenUnregistered: () => void;
}) {
  const [open, setOpen] = useState(false);
  const panelId = useId();
  const stack = <StackName>{connection.cloudformation_stack}</StackName>;
  const Chevron = open ? ChevronDown : ChevronRight;
  return (
    <div className="flex flex-col gap-3 border-t border-divider pt-4">
      <button
        type="button"
        aria-expanded={open}
        aria-controls={panelId}
        className={cn(buttonClass("subtle"), "-ml-2.5 self-start text-foreground")}
        onClick={() => setOpen(!open)}
      >
        <Chevron data-icon="inline-start" aria-hidden="true" />
        It failed in AWS
      </button>
      <div id={panelId} hidden={!open}>
        <DataTable columns={["w-80", undefined]} headings={["What AWS shows", "What to do"]} cellClass={helpCellClass}>
          <HelpRow aws="“Parameter validation failed: assertion error: Create this stack in the AWS account openplan's form names, shown as ExpectedAccountId under Parameters.”">
            AWS is signed in to another account. Nothing was created, but the stack failed and kept its name: delete {stack} in CloudFormation there, switch to{" "}
            {dashedAccount(connection.account_id)}, then open AWS again.
          </HelpRow>
          <HelpRow
            aws={
              <span className="flex flex-col gap-0.5">
                <Code>ROLLBACK_COMPLETE</Code>
                <span className="text-muted-foreground">or “Stack [{connection.cloudformation_stack}] already exists”</span>
              </span>
            }
          >
            The stack failed and kept its name. Delete {stack} in AWS before you open AWS again; its Events tab says why it failed.
          </HelpRow>
          {/* Only a stack that registers openplan can find it registered. */}
          {connection.create_identity_provider && (
            <HelpRow
              aws={
                <span className="wrap-anywhere">
                  “Resource of type 'AWS::IAM::OIDCProvider' with identifier '
                  <Code>{`arn:aws:iam::${connection.account_id}:oidc-provider/${issuer || "<openplan's issuer>"}`}</Code>' already exists.”
                </span>
              }
            >
              <span className="flex flex-col items-start gap-1.5">
                <span>openplan is already registered in this account. Nothing was created, but the stack failed and kept its name: delete {stack} in CloudFormation, then:</span>
                <button
                  type="button"
                  aria-disabled={held ? "true" : undefined}
                  className="inline-flex items-center gap-1.5 text-left font-medium text-primary hover:underline aria-disabled:opacity-50"
                  onClick={onOpenUnregistered}
                >
                  Tick “openplan is already registered in this account” and open AWS again
                  {opening ? (
                    <LoaderCircle aria-hidden="true" className="size-3.5 shrink-0 animate-spin" />
                  ) : (
                    <ExternalLink aria-hidden="true" className="size-3.5 shrink-0" />
                  )}
                  <span className="sr-only"> (opens in a new tab)</span>
                </button>
              </span>
            </HelpRow>
          )}
          <HelpRow aws={<Code>AccessDenied</Code>}>
            Your AWS sign-in can't create IAM roles. {canCopy ? "Copy the link for someone who can." : "Send the link to someone who can."}
          </HelpRow>
        </DataTable>
      </div>
    </div>
  );
}

// Help is prose: it wraps, and each side starts on the row's first line.
const helpCellClass = cn(metaCellClass, "py-3 align-top whitespace-normal");

function HelpRow({ aws, children }: { aws: ReactNode; children: ReactNode }) {
  return (
    <TableRow className="border-divider hover:bg-transparent">
      <TableCell className={helpCellClass}>{aws}</TableCell>
      <TableCell className={cn(helpCellClass, "text-muted-foreground")}>{children}</TableCell>
    </TableRow>
  );
}

/** A CloudFormation stack's name, in a sentence about it. */
function StackName({ children }: { children: string }) {
  return <span className="font-mono text-foreground">{children}</span>;
}

function Connected({ owner, connection, name, who, canManage, notes, focusOnMount, onChange, fallback, headingLevel = 2, children }: StatusProps) {
  const Heading = headingLevel === 3 ? "h3" : "h2";
  const tenantID = useTenantID();
  const { disconnect } = useAwsConnectionWrites(tenantID, owner);
  const headingRef = useFocusOnMount<HTMLHeadingElement>(focusOnMount);
  const disconnectRef = useRef<HTMLButtonElement>(null);
  const [asking, setAsking] = useState(false);

  return (
    <section aria-labelledby={`${owner.id}-aws`} className="flex flex-col gap-7">
      <div className="flex items-start justify-between gap-6">
        <div className="flex flex-col gap-1.5">
          <Heading id={`${owner.id}-aws`} ref={headingRef} tabIndex={-1} className="text-section-title outline-none">
            AWS
          </Heading>
          <StatusLabel icon={Check} tone="success" className="self-start">
            connected
          </StatusLabel>
        </div>
        {canManage && (
          <button
            ref={disconnectRef}
            type="button"
            aria-expanded={asking}
            className={cn(buttonClass("outline", "lg"), "shrink-0 text-destructive hover:text-destructive aria-expanded:text-destructive")}
            onClick={() => setAsking(true)}
          >
            <Unplug data-icon="inline-start" aria-hidden="true" />
            Disconnect
          </button>
        )}
      </div>
      {asking && (
        <div className="flex flex-col gap-2">
          <InlineConfirm
            question={`Disconnect ${name} from AWS?`}
            confirmLabel="Disconnect AWS"
            confirmIcon={Unplug}
            busy={disconnect.isPending}
            onConfirm={() => {
              onChange();
              disconnect.mutate();
            }}
            onCancel={() => {
              setAsking(false);
              disconnectRef.current?.focus();
            }}
          >
            {fallback ? `Runs go back to signing in with ${fallback}.` : "Runs stop signing in with these roles."} The roles stay in AWS until you delete the stack <StackName>{connection.cloudformation_stack}</StackName> there, and
            openplan's identity provider stays even then, since other connections in this account may use it.
          </InlineConfirm>
          {disconnect.isError && <ErrorLine>{apiErrorMessage(disconnect.error, "Something went wrong while disconnecting.")}</ErrorLine>}
        </div>
      )}
      <ConnectionFacts connection={connection} who={who} />
      {notes}
      {children}
    </section>
  );
}

/** Where the connection lives in AWS, what its roles may do, and who signs in with them. */
export function ConnectionFacts({ connection, who }: { connection: AWSConnection; who: string }) {
  return (
    <DetailList>
      <Detail term="Account" mono>
        {connection.account_id}
      </Detail>
      <Detail term="Plan role">
        <RoleFact name={connection.plan_role_name} policies={connection.plan_policy_arns} />
      </Detail>
      <Detail term="Apply role">
        <RoleFact name={connection.apply_role_name} policies={connection.apply_policy_arns} />
      </Detail>
      <Detail term="Who signs in with it">{who}</Detail>
      {connection.connected_at && (
        <Detail term="Connected">
          <TimeSince at={connection.connected_at} event="Connected" /> by {connection.connected_by_display_name}
        </Detail>
      )}
    </DetailList>
  );
}

// A role's name wraps only after a "-", so a line never ends inside a word.
function RoleFact({ name, policies }: { name: string; policies: string[] }) {
  return (
    <>
      <span className="block font-mono">
        <Breakable pieces={piecesAfter(name, "-")} />
      </span>
      <span className="block text-muted-foreground">
        {policies.length === 1 ? "policy" : "policies"}: {policies.map(policyName).join(", ")}
      </span>
    </>
  );
}

/**
 * What in one Environment wins over the roles of a connection beneath it,
 * before connecting and after, in one wording: its keys always, and its role
 * ARNs when it sits above the connection (roles). Information only (the
 * owner's call).
 */
export function EnvironmentNote({ aws, whose, roles }: { aws: EnvironmentAWS; whose: string; roles: boolean }) {
  const names = [...(aws.keys ? [ACCESS_KEY] : []), ...(roles ? aws.roles : [])];
  // Beneath the connection, these are overridden by it and say nothing.
  const off = roles ? aws.off : null;
  const audience = roles && aws.audience;
  if (names.length === 0 && !off && !audience) {
    return null;
  }
  // One block, so its lines sit together rather than a section's gap apart.
  return (
    <div className="flex flex-col gap-2">
      {names.length > 0 && (
        <InfoNote>
          {whose} Environment sets {listed(names.map((name) => <Code key={name}>{name}</Code>))}, which runs use ahead of these roles while{" "}
          {names.length === 1 ? "it's" : "they're"} there.
        </InfoNote>
      )}
      {off && (
        <InfoNote>
          {whose} Environment sets <Code>{PROVIDER_AUTH}</Code>{" "}
          {off.sensitive
            ? "as a secret, so runs sign in with these roles only if it is true."
            : off.value === "" || off.value === "false"
              ? `to ${off.value === "" ? "an empty value" : off.value}, so runs don't sign in with these roles.`
              : `to ${off.value}, which is neither true nor false, so runs fail before they sign in.`}
        </InfoNote>
      )}
      {audience && (
        <InfoNote>
          {whose} Environment sets <Code>{AUDIENCE}</Code>, so runs ask AWS for an audience these roles don't trust and can't sign in with them.
        </InfoNote>
      )}
    </div>
  );
}

/** An Environment that signs in with roles by itself: they're shown, and Connect AWS is still offered. */
export function HandSet({
  whose,
  where = "the Environment",
  environmentPath,
  roles,
  winning,
  headingLevel = 2,
  onConnect,
  focusOnMount
}: {
  whose: string;
  /** Which Environment, where more than one could be meant: "staging's Environment", or both. */
  where?: string;
  environmentPath: string;
  roles: NonNullable<EnvironmentAWS["handSet"]>;
  /** Whether its phase roles will win over a connection. */
  winning: boolean;
  headingLevel?: 2 | 3;
  onConnect: () => void;
  focusOnMount: boolean;
}) {
  const connectRef = useFocusOnMount<HTMLButtonElement>(focusOnMount);
  const headingId = useId();
  const Heading = headingLevel === 3 ? "h3" : "h2";
  return (
    <section aria-labelledby={headingId} className="flex flex-col gap-7">
      <div className="flex items-start justify-between gap-6">
        <div className="flex min-w-0 flex-col gap-1.5">
          <Heading id={headingId} className="text-section-title">
            AWS
          </Heading>
          {/* It names a template or a stack, so it can be long: it wraps
              rather than push the button out of a narrow panel. */}
          <StatusLabel icon={KeyRound} tone="settled" className="self-start whitespace-normal [&>svg]:h-lh [&>svg]:self-start">
            signs in with roles set by hand in {where}
          </StatusLabel>
        </div>
        <button ref={connectRef} type="button" className={cn(buttonClass("outline", "lg"), "shrink-0")} onClick={onConnect}>
          Connect AWS
        </button>
      </div>
      <dl className="grid grid-cols-2 gap-x-8 gap-y-4">
        <HandSetRole term="Plan role" entry={roles.plan} />
        <HandSetRole term="Apply role" entry={roles.apply} />
      </dl>
      {winning && (
        <InfoNote>
          Entries in {whose}{" "}
          <Link to={environmentPath} className="font-medium text-primary hover:underline">
            Environment
          </Link>{" "}
          win over a connection, so after you connect, runs keep these roles until you remove them there.
        </InfoNote>
      )}
    </section>
  );
}

function HandSetRole({ term, entry }: { term: string; entry?: CredentialMetadata }) {
  return (
    <Detail term={term}>
      {entry && (
        <>
          {/* A secret's value never comes back: its name says where it is. */}
          {entry.value ? (
            <span className="block font-mono">
              <Breakable pieces={piecesAfter(entry.value, ":/")} />
            </span>
          ) : (
            <span className="block text-muted-foreground">a secret</span>
          )}
          <span className="block text-muted-foreground">
            from <Code>{entry.name}</Code>
          </span>
        </>
      )}
    </Detail>
  );
}
