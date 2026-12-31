import { Cloud, LoaderCircle, TriangleAlert } from "lucide-react";
import { Fragment, type ReactNode } from "react";
import { Link, useParams } from "react-router";
import { TableCell, TableRow } from "@/components/ui/table";
import { useAwsConnectionQuery, useCredentials, useStackQuery, useStackTemplateAwsConnectionsQuery, useStackTemplateCredentialsQuery } from "../../api/queries";
import type { AWSConnection, CredentialMetadata, StackTemplate } from "../../api/types";
import { useTenantID } from "../../auth/useTenantID";
import { buttonClass } from "../../shared/buttonClass";
import DataTable, { metaCellClass } from "../../shared/DataTable";
import EmptyState from "../../shared/EmptyState";
import ExternalLink from "../../shared/ExternalLink";
import LoadError from "../../shared/LoadError";
import LoadingLine from "../../shared/LoadingLine";
import { useQueryErrorBoundary } from "../../shared/queryErrorBoundary";
import StatusLabel from "../../shared/StatusLabel";
import { cn } from "@/lib/utils";
import AwsConnectionStatus, {
  BY_HAND_DOCS,
  EnvironmentNote,
  environmentAWS,
  HandSet,
  type PhaseSignIn,
  RaceNotice,
  templateSignIn,
  useConnectFlow,
  useFocusOnMount,
  viewerDescription
} from "./AwsConnectionStatus";
import ConnectAwsForm from "./ConnectAwsForm";
import StackSectionPanel from "./StackSectionPanel";
import { stackTemplatePath } from "./templateSelection";
import { stackTemplateLabel } from "./stackWorkflow";

/**
 * /stacks/:stackId/cloud-credentials: how every template in a stack signs in
 * to AWS, in the panel beside its templates. Nothing connected, roles set by hand in its Environment, the
 * Connect AWS form, waiting for someone to finish in AWS, or connected, with
 * which connection each template signs in with. Everyone who can view the
 * stack reads it; only who manages its credentials changes it, and only they
 * can read its Environment, so a viewer's page knows nothing of it.
 */
export default function CloudCredentialsScreen() {
  const tenantID = useTenantID();
  const { stackId = "" } = useParams<{ stackId: string }>();
  const stackView = useStackQuery(tenantID, stackId).data;
  const stackName = stackView?.stack.name ?? stackId;
  // The API's can_manage_credentials is can_manage_access in the
  // authorization model, so the stack's own capability says who may write.
  const canManage = stackView?.stack.effective_capabilities.can_manage_access ?? false;
  const owner = { scope: "stacks", id: stackId } as const;
  const get = useAwsConnectionQuery(tenantID, owner);
  const environment = useCredentials(tenantID, { scope: "stacks", id: canManage ? stackId : "" }).list;
  const boundary = useQueryErrorBoundary(get.error);
  const connection = get.data;
  const flow = useConnectFlow(connection);

  let content: ReactNode;
  if (!stackView || get.status === "pending" || (canManage && environment.status === "pending")) {
    content = <LoadingLine>Loading cloud credentials…</LoadingLine>;
  } else if (get.status === "error") {
    content = boundary ?? (
      <LoadError error={get.error} onRetry={() => void get.refetch()}>
        Something went wrong while loading the cloud credentials.
      </LoadError>
    );
  } else {
    // An Environment that failed to load says nothing: the page then shows
    // no notes about it, rather than hold the connection back.
    const aws = environmentAWS(environment.data ?? []);
    const whose = `${stackName}'s`;
    if (connection) {
      content = (
        <AwsConnectionStatus
          owner={owner}
          connection={connection}
          name={stackName}
          who={`Every template in ${stackName}`}
          canManage={canManage}
          handoff={flow.handoff}
          notes={<EnvironmentNote aws={aws} whose={whose} roles />}
          headingLevel={3}
          focusOnMount={flow.moved}
          onChange={flow.markMoved}
          onRace={flow.lostRace}
        >
          {connection.status === "connected" && stackView.templates.length > 0 && (
            <TemplateConnections stackId={stackId} templates={stackView.templates} connection={connection} canManage={canManage} stackEnvironment={environment.data ?? []} />
          )}
        </AwsConnectionStatus>
      );
    } else if (flow.connecting) {
      content = (
        <ConnectAwsForm
          owner={owner}
          heading="Connect AWS"
          headingLevel={3}
          scope={`For every template in ${stackName}, and any added later.`}
          registered={aws.handSet !== null}
          issuer={stackView.workload_identity?.issuer ?? ""}
          notes={<EnvironmentNote aws={aws} whose={whose} roles />}
          handoff={flow.handoff}
          onStart={flow.markMoved}
          onRace={flow.lostRace}
          onCancel={flow.cancel}
        />
      );
    } else if (aws.handSet) {
      content = (
        <HandSet
          whose={whose}
          environmentPath={`/stacks/${stackId}/environment`}
          roles={aws.handSet}
          winning={aws.roles.length > 0}
          headingLevel={3}
          onConnect={flow.connect}
          focusOnMount={flow.moved}
        />
      );
    } else {
      content = <NotConnected stackName={stackName} canManage={canManage} onConnect={flow.connect} focusOnMount={flow.moved} />;
    }
  }

  return (
    <StackSectionPanel title="Cloud credentials" scope={`How the templates in ${stackName} sign in to AWS.`}>
      <RaceNotice race={flow.race} connection={connection} />
      {content}
    </StackSectionPanel>
  );
}

function NotConnected({ stackName, canManage, onConnect, focusOnMount }: { stackName: string; canManage: boolean; onConnect: () => void; focusOnMount: boolean }) {
  const connectRef = useFocusOnMount<HTMLButtonElement>(focusOnMount);
  return (
    <EmptyState
      icon={Cloud}
      titleAs="h3"
      title={`${stackName} isn't connected to AWS`}
      description={canManage ? connectingDoes(stackName) : viewerDescription(stackName)}
      action={
        canManage && (
          <div className="flex flex-col items-center gap-4">
            <button ref={connectRef} type="button" className={buttonClass("primary", "lg")} onClick={onConnect}>
              Connect AWS
            </button>
            <ExternalLink href={BY_HAND_DOCS} site="GitHub" mono={false} className="text-muted-foreground">
              Set it up yourself, with Terraform or the CLI
            </ExternalLink>
          </div>
        )
      }
    />
  );
}

// "the Environment's role", the widest words, plus the cell's padding; an
// account is 12 mono digits. The template's name takes what is left, down to
// 160px, a typical name and the cell's padding; narrower than that (608px in
// all) the table scrolls, the name held.
const SIGNS_IN_WIDTH = "w-40";
const ACCOUNT_WIDTH = "w-32";

/** How a row's own connection or Environment stands: read, or not yet, or failed. */
type ListStatus = "pending" | "error" | "success";

/**
 * What each template in the stack signs in with, plans and applies apart,
 * since an Environment can set one phase's role and not the other's: this
 * connection, its own, a role or key in an Environment, or nothing. Only who
 * manages the stack's credentials can read the Environments, so a viewer's
 * rows name connections alone. Every template's own connection, and every
 * Environment, come in one list each for the stack (#854), not one request a
 * row.
 */
function TemplateConnections({
  stackId,
  templates,
  connection,
  canManage,
  stackEnvironment
}: {
  stackId: string;
  templates: StackTemplate[];
  connection: AWSConnection;
  canManage: boolean;
  /** The stack's Environment, as the page read it. */
  stackEnvironment: CredentialMetadata[];
}) {
  const tenantID = useTenantID();
  const owns = useStackTemplateAwsConnectionsQuery(tenantID, stackId);
  const environments = useStackTemplateCredentialsQuery(tenantID, canManage ? stackId : "");
  // A viewer can't read the Environments, so there are none to wait for.
  const environmentStatus: ListStatus = canManage ? environments.status : "success";
  return (
    <section aria-labelledby="aws-templates" className="flex flex-col gap-3">
      <h4 id="aws-templates" className="text-section-title">
        Templates
      </h4>
      <DataTable columns={[undefined, SIGNS_IN_WIDTH, SIGNS_IN_WIDTH, ACCOUNT_WIDTH]} headings={["Template", "Plans", "Applies", "Account"]} cellClass={metaCellClass} pinFirstColumn label="Templates" className="min-w-152">
        {templates.map((stackTemplate) => (
          <TemplateConnectionRow
            key={stackTemplate.id}
            stackId={stackId}
            stackTemplate={stackTemplate}
            label={stackTemplateLabel(stackTemplate, templates)}
            connection={connection}
            stackEnvironment={stackEnvironment}
            own={{ status: owns.status, connection: owns.data?.find((own) => own.stack_template_id === stackTemplate.id) ?? null }}
            environment={{
              status: environmentStatus,
              credentials: (environments.data ?? []).filter((credential) => credential.stack_template_id === stackTemplate.id)
            }}
          />
        ))}
      </DataTable>
    </section>
  );
}

function TemplateConnectionRow({
  stackId,
  stackTemplate,
  label,
  connection,
  stackEnvironment,
  own,
  environment
}: {
  stackId: string;
  stackTemplate: StackTemplate;
  /** Its label, tagged where another of the stack's installs shares it. */
  label: string;
  connection: AWSConnection;
  stackEnvironment: CredentialMetadata[];
  /** Its own connection, from the stack's list: null when it has none. */
  own: { status: ListStatus; connection: AWSConnection | null };
  /** Its Environment, from the stack's list. */
  environment: { status: ListStatus; credentials: CredentialMetadata[] };
}) {
  const loading = own.status === "pending" || environment.status === "pending";
  // An Environment that failed to load says nothing, as on the page.
  const layers = { stackConnection: connection, stackEnvironment, templateConnection: own.connection, templateEnvironment: environment.credentials };
  const signIn = loading ? null : templateSignIn(layers);
  // Without its own connection the template's rows can't be told, unless a
  // key wins over every role anyway.
  const unread = !loading && own.status === "error" && signIn?.plan.by !== "key";
  const phases = signIn && !unread ? [signIn.plan, signIn.apply] : [];
  const accounts = [...new Set(phases.flatMap((phase) => (phase.by === "role" && phase.account ? [phase.account] : [])))];
  return (
    <TableRow className="h-12 border-divider hover:bg-transparent">
      <TableCell className={metaCellClass}>
        <Link to={`/stacks/${stackId}/templates/${stackTemplate.id}`} title={label} className="block truncate font-mono text-foreground hover:text-primary hover:underline">
          {label}
        </Link>
      </TableCell>
      {loading && (
        <TableCell colSpan={2} className={metaCellClass}>
          <StatusLabel icon={LoaderCircle} tone="settled">
            loading
          </StatusLabel>
        </TableCell>
      )}
      {unread && (
        <TableCell colSpan={2} className={metaCellClass}>
          <StatusLabel icon={TriangleAlert} tone="failed">
            couldn't load
          </StatusLabel>
        </TableCell>
      )}
      {phases.map((phase, index) => (
        <TableCell key={index} className={metaCellClass}>
          <PhaseCell stackId={stackId} stackTemplateId={stackTemplate.id} phase={phase} />
        </TableCell>
      ))}
      {/* Plans and applies in two accounts take a line each. */}
      <TableCell className={cn(metaCellClass, "font-mono text-muted-foreground")}>
        {accounts.map((account, index) => (
          <Fragment key={account}>
            {index > 0 && " "}
            <span className="block">{account}</span>
          </Fragment>
        ))}
      </TableCell>
    </TableRow>
  );
}

/** One phase's sign-in, linked to where it is set when that's elsewhere. */
function PhaseCell({ stackId, stackTemplateId, phase }: { stackId: string; stackTemplateId: string; phase: PhaseSignIn }) {
  if (phase.by === "nothing") {
    return <span className="text-muted-foreground">doesn't sign in</span>;
  }
  if (phase.by === "error") {
    return (
      <StatusLabel icon={TriangleAlert} tone="attention">
        can't sign in
      </StatusLabel>
    );
  }
  if (phase.by === "role" && phase.set === "connection") {
    return phase.from === "stack" ? (
      "this connection"
    ) : (
      <Link to={stackTemplatePath(stackId, stackTemplateId, "cloud-credentials")} className="text-primary hover:underline">
        its own connection
      </Link>
    );
  }
  const what = phase.by === "key" ? "key" : "role";
  return phase.from === "template" ? (
    <Link to={stackTemplatePath(stackId, stackTemplateId, "environment")} className="text-primary hover:underline">
      its Environment's {what}
    </Link>
  ) : (
    <Link to={`/stacks/${stackId}/environment`} className="text-primary hover:underline">
      the Environment's {what}
    </Link>
  );
}

/** What connecting a stack does, for someone who can. */
function connectingDoes(stackName: string): string {
  return `Plans in ${stackName} then sign in to AWS with a read role and applies with a write role, each for the length of the run. openplan keeps no AWS key.`;
}
