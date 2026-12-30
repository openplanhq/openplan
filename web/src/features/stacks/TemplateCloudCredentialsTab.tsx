import { ArrowRight, Check, Cloud, Hourglass } from "lucide-react";
import { useId } from "react";
import type { ReactNode } from "react";
import { Link } from "react-router";
import { useAwsConnectionQuery, useCredentials, useStackQuery } from "../../api/queries";
import type { AWSConnection, CredentialMetadata } from "../../api/types";
import { useAuth } from "../../auth/AuthContext";
import { useTenantID } from "../../auth/useTenantID";
import { buttonClass } from "../../shared/buttonClass";
import EmptyState from "../../shared/EmptyState";
import ExternalLink from "../../shared/ExternalLink";
import LoadError from "../../shared/LoadError";
import LoadingLine from "../../shared/LoadingLine";
import { useQueryErrorBoundary } from "../../shared/queryErrorBoundary";
import Separator from "../../shared/Separator";
import StatusLabel from "../../shared/StatusLabel";
import { cn } from "@/lib/utils";
import AwsConnectionStatus, {
  BY_HAND_DOCS,
  ConnectionFacts,
  EnvironmentNote,
  environmentAWS,
  HandSet,
  notReplaced,
  RaceNotice,
  useConnectFlow,
  useFocusOnMount,
  viewerDescription
} from "./AwsConnectionStatus";
import ConnectAwsForm from "./ConnectAwsForm";
import { useStackTemplate } from "./stackTemplateContext";
import { stackTemplateLabel } from "./stackWorkflow";
import { stackTemplatePath } from "./templateSelection";

/**
 * /stacks/:stackId/templates/:stackTemplateId/cloud-credentials: how one
 * template signs in to AWS. Where you start is the scope (the owner,
 * 2026-12-08): a connection started here signs in this template alone and
 * wins over the stack's. Without one the template signs in with the stack's,
 * so while the stack has none the tab leads with the stack's page.
 *
 * A run's Environment stacks up, lowest first: the stack's connection, the
 * stack's Environment, this template's connection, its Environment. So the
 * notes say what sits above whichever connection signs in, and static keys
 * win from any layer. Only who manages credentials can read either
 * Environment, so a viewer's tab says nothing about them.
 */
export default function TemplateCloudCredentialsTab() {
  const tenantID = useTenantID();
  const { stackId, stackTemplate } = useStackTemplate();
  const stackView = useStackQuery(tenantID, stackId).data;
  const stackName = stackView?.stack.name ?? stackId;
  const canManage = stackView?.stack.effective_capabilities.can_manage_access ?? false;
  const label = stackTemplateLabel(stackTemplate, stackView?.templates ?? []);
  const owner = { scope: "stack-templates", id: stackTemplate.id } as const;
  const own = useAwsConnectionQuery(tenantID, owner);
  const stacks = useAwsConnectionQuery(tenantID, { scope: "stacks", id: stackId });
  const environment = useCredentials(tenantID, { scope: "stack-templates", id: canManage ? stackTemplate.id : "" }).list;
  const stackEnvironment = useCredentials(tenantID, { scope: "stacks", id: canManage ? stackId : "" }).list;
  const boundary = useQueryErrorBoundary(own.error ?? stacks.error);
  const flow = useConnectFlow(own.data);

  // What a write that lost to someone else's found sits over whichever
  // view its re-read brings. One column, so the empty region adds no gap.
  return (
    <div className="flex min-w-0 flex-col">
      <RaceNotice race={flow.race} connection={own.data} />
      {tabView()}
    </div>
  );

  function tabView(): ReactNode {
    if (own.status === "pending" || stacks.status === "pending" || (canManage && (environment.status === "pending" || stackEnvironment.status === "pending"))) {
      return <LoadingLine>Loading cloud credentials…</LoadingLine>;
    }
    if (own.status === "error" || stacks.status === "error") {
      return (
        boundary ?? (
          <LoadError
            error={own.error ?? stacks.error}
            onRetry={() => {
              void own.refetch();
              void stacks.refetch();
            }}
          >
            Something went wrong while loading this template's cloud credentials.
          </LoadError>
        )
      );
    }

    // An Environment that failed to load says nothing, as on the stack's page.
    const ofTemplate = environment.data ?? [];
    const ofStack = notReplaced(stackEnvironment.data ?? [], ofTemplate);
    const aws = environmentAWS(ofTemplate);
    const stackAws = environmentAWS(ofStack);
    // The roles set by hand that this template's runs get, from either one.
    const { handSet } = environmentAWS([...ofStack, ...ofTemplate]);
    const whose = `${label}'s`;
    const stackWhose = `${stackName}'s`;
    const inherited = stacks.data?.status === "connected" ? stacks.data : null;

    if (own.data) {
      return (
        <AwsConnectionStatus
          owner={owner}
          connection={own.data}
          name={label}
          who={`Only ${label}`}
          canManage={canManage}
          handoff={flow.handoff}
          notes={
            <>
              <EnvironmentNote aws={aws} whose={whose} roles />
              {/* The stack's role ARNs sit beneath this template's connection; its keys still win. */}
              <EnvironmentNote aws={stackAws} whose={stackWhose} roles={false} />
            </>
          }
          headingLevel={3}
          focusOnMount={flow.moved}
          onChange={flow.markMoved}
          onRace={flow.lostRace}
          fallback={inherited ? `${stackWhose} roles` : undefined}
        />
      );
    }
    if (flow.connecting) {
      return (
        <ConnectAwsForm
          owner={owner}
          heading={`Connect AWS for ${label}`}
          headingLevel={3}
          scope={`Only ${label}.${inherited ? ` The other templates keep signing in with ${stackWhose} connection.` : ""}`}
          account={inherited?.account_id}
          // Roles set by hand in either Environment mean openplan is
          // registered, the stack's too where this template doesn't use them.
          registered={(handSet ?? environmentAWS(stackEnvironment.data ?? []).handSet) !== null}
          // The stack's connection registered openplan in its account.
          registeredIn={inherited ? [inherited.account_id] : []}
          issuer={stackTemplate.workload_identity?.issuer ?? ""}
          notes={
            <>
              <EnvironmentNote aws={aws} whose={whose} roles />
              <EnvironmentNote aws={stackAws} whose={stackWhose} roles={false} />
            </>
          }
          handoff={flow.handoff}
          onStart={flow.markMoved}
          onRace={flow.lostRace}
          onCancel={flow.cancel}
        />
      );
    }
    // The stack's connection, connected or on its way: it covers this template.
    const stackConnection = inherited ?? (stacks.data?.status === "waiting" && !handSet ? stacks.data : null);
    if (stackConnection) {
      return (
        <StackConnection
          connection={stackConnection}
          stackId={stackId}
          stackName={stackName}
          label={label}
          canManage={canManage}
          notes={
            <>
              <EnvironmentNote aws={aws} whose={whose} roles />
              <EnvironmentNote aws={stackAws} whose={stackWhose} roles />
            </>
          }
          onConnect={flow.connect}
          focusOnMount={flow.moved}
        />
      );
    }
    if (handSet) {
      const setIn = (entries: CredentialMetadata[]) => [handSet.plan, handSet.apply].some((role) => role && entries.includes(role));
      const where = setIn(ofTemplate) ? (setIn(ofStack) ? `${whose} and ${stackWhose} Environments` : `${whose} Environment`) : `${stackWhose} Environment`;
      return (
        <HandSet
          whose={whose}
          where={where}
          environmentPath={stackTemplatePath(stackId, stackTemplate.id, "environment")}
          roles={handSet}
          // Only the template's win over a connection started here.
          winning={!setIn(ofStack)}
          headingLevel={3}
          onConnect={flow.connect}
          focusOnMount={flow.moved}
        />
      );
    }
    return <NotConnected stackId={stackId} stackName={stackName} label={label} canManage={canManage} onConnect={flow.connect} focusOnMount={flow.moved} />;
  }
}

/**
 * The stack's connection, which this template signs in with until it has its
 * own: connected, with its facts, or still waiting for someone to finish in
 * AWS, which the stack's page is where to finish.
 */
function StackConnection({
  connection,
  stackId,
  stackName,
  label,
  canManage,
  notes,
  onConnect,
  focusOnMount
}: {
  connection: AWSConnection;
  stackId: string;
  stackName: string;
  label: string;
  canManage: boolean;
  notes: ReactNode;
  onConnect: () => void;
  focusOnMount: boolean;
}) {
  const { me } = useAuth();
  const connectRef = useFocusOnMount<HTMLButtonElement>(focusOnMount);
  const headingId = useId();
  const waiting = connection.status === "waiting";
  const starter = connection.started_by === me?.sub ? "you" : connection.started_by_display_name;
  return (
    <section aria-labelledby={headingId} className="flex flex-col gap-5">
      {/* The status line keeps one line beside the button; in a narrow
          panel (1024px) the button goes under it instead of splitting it. */}
      <div className="flex flex-wrap items-start justify-between gap-x-6 gap-y-4">
        <div className="flex min-w-0 flex-1 basis-90 flex-col gap-1.5">
          <h3 id={headingId} className="text-section-title">
            AWS
          </h3>
          <p className="flex flex-wrap items-baseline gap-x-2 text-meta text-muted-foreground">
            {waiting ? (
              <StatusLabel icon={Hourglass} tone="attention" strong>
                waiting for {starter} to finish in AWS
              </StatusLabel>
            ) : (
              <StatusLabel icon={Check} tone="success">
                connected
              </StatusLabel>
            )}
            <Separator />
            <span>
              {waiting ? "on" : "from"}{" "}
              <Link to={`/stacks/${stackId}/cloud-credentials`} className="text-primary hover:underline">
                {stackName}'s Cloud credentials page
              </Link>
            </span>
          </p>
        </div>
        {canManage && (
          <button ref={connectRef} type="button" className={cn(buttonClass("outline", "lg"), "shrink-0")} onClick={onConnect}>
            Connect {label} separately
          </button>
        )}
      </div>
      {waiting ? (
        <p className="text-meta text-muted-foreground">Until the roles are created, runs of {label} don't sign in to AWS.</p>
      ) : (
        <>
          <ConnectionFacts connection={connection} who={`Every template in ${stackName}`} />
          {notes}
        </>
      )}
    </section>
  );
}

/** Nothing signs this template in: connecting the stack leads, since it covers every template. */
function NotConnected({
  stackId,
  stackName,
  label,
  canManage,
  onConnect,
  focusOnMount
}: {
  stackId: string;
  stackName: string;
  label: string;
  canManage: boolean;
  onConnect: () => void;
  focusOnMount: boolean;
}) {
  const connectRef = useFocusOnMount<HTMLButtonElement>(focusOnMount);
  return (
    <EmptyState
      icon={Cloud}
      titleAs="h3"
      title={`${label} isn't connected to AWS`}
      description={
        canManage ? "Plans then sign in to AWS with a read role and applies with a write role, each for the length of the run. openplan keeps no AWS key." : viewerDescription(stackName)
      }
      action={
        canManage && (
          <div className="flex flex-col items-center gap-4">
            <div className="flex flex-wrap items-center justify-center gap-2">
              <Link to={`/stacks/${stackId}/cloud-credentials`} className={buttonClass("primary", "lg")}>
                Connect every template in {stackName}
                <ArrowRight data-icon="inline-end" aria-hidden="true" />
              </Link>
              <button ref={connectRef} type="button" className={buttonClass("outline", "lg")} onClick={onConnect}>
                Connect only {label}
              </button>
            </div>
            <ExternalLink href={BY_HAND_DOCS} site="GitHub" mono={false} className="text-muted-foreground">
              Set it up yourself, with Terraform or the CLI
            </ExternalLink>
          </div>
        )
      }
    />
  );
}
