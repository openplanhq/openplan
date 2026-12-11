import { Check, ChevronDown, ChevronRight, Copy, ExternalLink, Hourglass, Info, Unplug } from "lucide-react";
import { useEffect, useId, useRef, useState } from "react";
import type { ReactNode, RefObject } from "react";
import { TableCell, TableRow } from "@/components/ui/table";
import { useAwsConnectionWrites } from "../../api/queries";
import { apiErrorMessage } from "../../api/problems";
import type { AWSConnection, CredentialMetadata, CredentialOwner } from "../../api/types";
import { useAuth } from "../../auth/AuthContext";
import { useTenantID } from "../../auth/useTenantID";
import { Breakable, piecesAfter } from "../../shared/breakAfter";
import BusyIcon from "../../shared/BusyIcon";
import { buttonClass } from "../../shared/buttonClass";
import Code from "../../shared/Code";
import DataTable, { metaCellClass } from "../../shared/DataTable";
import { Detail, DetailList } from "../../shared/DetailList";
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

const ACCESS_KEY = "AWS_ACCESS_KEY_ID";
const PROVIDER_AUTH = "OPENPLAN_AWS_PROVIDER_AUTH";
const PLAN_ROLE = "OPENPLAN_AWS_PLAN_ROLE_ARN";
const APPLY_ROLE = "OPENPLAN_AWS_APPLY_ROLE_ARN";
const RUN_ROLE = "OPENPLAN_AWS_RUN_ROLE_ARN";

/** What an Environment does to AWS sign-in, read from the entries it lists. */
export interface EnvironmentAWS {
  /** Static keys: they win over any role. */
  keys: boolean;
  /** The phase role ARNs it sets, which win over a connection's for that phase. */
  roles: string[];
  /** The roles it signs in with by itself, when it turns AWS sign-in on. */
  handSet: { plan?: CredentialMetadata; apply?: CredentialMetadata } | null;
}

// A connection sits beneath its scope's Environment, so the Environment's
// entries win: static keys over any role, and a phase's role ARN over the
// connection's. OPENPLAN_AWS_RUN_ROLE_ARN doesn't win: a run reads its
// phase's own ARN first, and a connection sets both.
export function environmentAWS(credentials: CredentialMetadata[]): EnvironmentAWS {
  const byName = new Map(credentials.map((credential) => [credential.name, credential]));
  const auth = byName.get(PROVIDER_AUTH);
  // A secret's value never comes back, so a sensitive switch counts as on.
  const on = auth !== undefined && (auth.sensitive || auth.value === "true");
  const plan = byName.get(PLAN_ROLE) ?? byName.get(RUN_ROLE);
  const apply = byName.get(APPLY_ROLE) ?? byName.get(RUN_ROLE);
  return {
    keys: byName.has(ACCESS_KEY),
    roles: [PLAN_ROLE, APPLY_ROLE].filter((name) => byName.has(name)),
    handSet: on && (plan || apply) ? { plan, apply } : null
  };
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
export function InfoNote({ children }: { children: ReactNode }) {
  return (
    <p className="flex gap-1.5 text-meta text-muted-foreground">
      <Info aria-hidden="true" strokeWidth={2.25} className="mt-0.5 size-3.5 shrink-0" />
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
  const [copies, setCopies] = useState(0);
  return {
    opened,
    copies,
    canCopy: Boolean(navigator.clipboard),
    /** Opens the link in a new tab; a browser that blocks it leaves the label at "Open AWS". */
    open(link: string) {
      const tab = window.open(link, "_blank");
      if (tab) {
        // AWS's page gets no handle back on openplan's.
        tab.opener = null;
        setOpened(true);
      }
    },
    markOpened: () => setOpened(true),
    copy: (link: string) =>
      navigator.clipboard.writeText(link).then(
        () => setCopies((count) => count + 1),
        () => undefined
      )
  };
}

export type Handoff = ReturnType<typeof useHandoff>;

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
  /** What follows the connected view: which templates sign in with it. */
  children?: ReactNode;
}

export default function AwsConnectionStatus(props: StatusProps) {
  return props.connection.status === "waiting" ? <Waiting {...props} /> : <Connected {...props} />;
}

function Waiting({ owner, connection, who, canManage, handoff, focusOnMount, onChange }: StatusProps) {
  const { me } = useAuth();
  const tenantID = useTenantID();
  const { start, confirm, disconnect } = useAwsConnectionWrites(tenantID, owner);
  const headingRef = useFocusOnMount<HTMLHeadingElement>(focusOnMount);
  const mine = connection.started_by === me?.sub;
  const link = connection.quick_create_url ?? "";
  const refused = [confirm, disconnect, start].find((mutation) => mutation.isError)?.error;

  return (
    <section aria-labelledby={`${owner.id}-aws`} className="flex flex-col gap-6">
      <div className="flex flex-col gap-1.5">
        <h2 id={`${owner.id}-aws`} ref={headingRef} tabIndex={-1} className="text-section-title outline-none">
          {canManage ? "Finish in AWS" : "AWS"}
        </h2>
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
                aria-disabled={confirm.isPending ? "true" : undefined}
                onClick={() => {
                  if (confirm.isPending) return;
                  onChange();
                  confirm.mutate();
                }}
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
              <button
                type="button"
                className={cn(buttonClass("subtle", "lg"), "text-foreground")}
                onClick={() => {
                  if (disconnect.isPending) return;
                  onChange();
                  disconnect.mutate();
                }}
              >
                Cancel
              </button>
            </div>
            {refused !== undefined && <ErrorLine>{apiErrorMessage(refused, "Something went wrong. Try again.")}</ErrorLine>}
          </div>
          <FailedInAWS
            connection={connection}
            issuer={issuerHost(linkIssuer(link))}
            canCopy={handoff.canCopy}
            onOpenUnregistered={() => {
              if (start.isPending) return;
              start
                .mutateAsync({
                  account_id: connection.account_id,
                  plan_policy_arns: connection.plan_policy_arns,
                  apply_policy_arns: connection.apply_policy_arns,
                  create_identity_provider: false
                })
                .then((started) => started.quick_create_url && handoff.open(started.quick_create_url), () => undefined);
            }}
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
          <span aria-hidden="true" className="flex size-5.5 shrink-0 items-center justify-center rounded-full border text-caption font-medium text-muted-foreground">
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
  onOpenUnregistered
}: {
  connection: AWSConnection;
  issuer: string;
  canCopy: boolean;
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
                <button type="button" className="inline-flex items-center gap-1.5 text-left font-medium text-primary hover:underline" onClick={onOpenUnregistered}>
                  Tick “openplan is already registered in this account” and open AWS again
                  <ExternalLink aria-hidden="true" className="size-3.5 shrink-0" />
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

function Connected({ owner, connection, name, who, canManage, notes, focusOnMount, onChange, children }: StatusProps) {
  const tenantID = useTenantID();
  const { disconnect } = useAwsConnectionWrites(tenantID, owner);
  const headingRef = useFocusOnMount<HTMLHeadingElement>(focusOnMount);
  const disconnectRef = useRef<HTMLButtonElement>(null);
  const [asking, setAsking] = useState(false);

  return (
    <section aria-labelledby={`${owner.id}-aws`} className="flex flex-col gap-7">
      <div className="flex items-start justify-between gap-6">
        <div className="flex flex-col gap-1.5">
          <h2 id={`${owner.id}-aws`} ref={headingRef} tabIndex={-1} className="text-section-title outline-none">
            AWS
          </h2>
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
            Runs stop signing in with these roles. The roles stay in AWS until you delete the stack <StackName>{connection.cloudformation_stack}</StackName> there, and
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
function ConnectionFacts({ connection, who }: { connection: AWSConnection; who: string }) {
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
