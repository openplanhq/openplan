import { ArrowRight, Check, Cloud } from "lucide-react";
import { useId } from "react";
import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { useAwsConnectionQuery, useCredentials, useStackQuery } from "../../api/queries";
import type { AWSConnection } from "../../api/types";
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
  InfoNote,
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
  const label = stackTemplateLabel(stackTemplate);
  const owner = { scope: "stack-templates", id: stackTemplate.id } as const;
  const own = useAwsConnectionQuery(tenantID, owner);
  const stacks = useAwsConnectionQuery(tenantID, { scope: "stacks", id: stackId });
  const environment = useCredentials(tenantID, { scope: "stack-templates", id: canManage ? stackTemplate.id : "" }).list;
  const stackEnvironment = useCredentials(tenantID, { scope: "stacks", id: canManage ? stackId : "" }).list;
  const boundary = useQueryErrorBoundary(own.error ?? stacks.error);
  const flow = useConnectFlow(own.data);

  // What a write that lost to someone else's found sits over whichever
  // view its re-read brings.
  return (
    <>
      {flow.notice && <InfoNote live>{flow.notice}</InfoNote>}
      {tabView()}
    </>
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
    const aws = environmentAWS(environment.data ?? []);
    const stackAws = environmentAWS(stackEnvironment.data ?? []);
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
          onNotice={flow.say}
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
          registered={aws.handSet !== null}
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
          onNotice={flow.say}
          onCancel={flow.cancel}
        />
      );
    }
    if (inherited) {
      return (
        <Inherited
          connection={inherited}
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
    // Roles set by hand in this template's Environment, or else in the stack's.
    // Only the template's win over a connection started here.
    if (aws.handSet || stackAws.handSet) {
      return (
        <HandSet
          whose={aws.handSet ? whose : stackWhose}
          where={`${aws.handSet ? whose : stackWhose} Environment`}
          environmentPath={aws.handSet ? stackTemplatePath(stackId, stackTemplate.id, "environment") : `/stacks/${stackId}/environment`}
          roles={aws.handSet ?? stackAws.handSet!}
          winning={aws.handSet !== null && aws.roles.length > 0}
          headingLevel={3}
          onConnect={flow.connect}
          focusOnMount={flow.moved}
        />
      );
    }
    return <NotConnected stackId={stackId} stackName={stackName} label={label} canManage={canManage} onConnect={flow.connect} focusOnMount={flow.moved} />;
  }
}

/** The stack's connection, which this template signs in with until it has its own. */
function Inherited({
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
  const connectRef = useFocusOnMount<HTMLButtonElement>(focusOnMount);
  const headingId = useId();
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
            <StatusLabel icon={Check} tone="success">
              connected
            </StatusLabel>
            <Separator />
            <span>
              from{" "}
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
      <ConnectionFacts connection={connection} who={`Every template in ${stackName}`} />
      {notes}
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
