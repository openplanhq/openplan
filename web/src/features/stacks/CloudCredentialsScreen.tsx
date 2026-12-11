import { Cloud, KeyRound } from "lucide-react";
import { useState } from "react";
import type { ReactNode } from "react";
import { Link, useParams } from "react-router-dom";
import { TableCell, TableRow } from "@/components/ui/table";
import { useAwsConnectionQuery, useCredentials, useStackQuery } from "../../api/queries";
import type { AWSConnection, CredentialMetadata, StackTemplate } from "../../api/types";
import { useTenantID } from "../../auth/useTenantID";
import { buttonClass } from "../../shared/buttonClass";
import Code from "../../shared/Code";
import DataTable, { metaCellClass } from "../../shared/DataTable";
import { Detail } from "../../shared/DetailList";
import EmptyState from "../../shared/EmptyState";
import ExternalLink from "../../shared/ExternalLink";
import LoadError from "../../shared/LoadError";
import LoadingLine from "../../shared/LoadingLine";
import PageHeader from "../../shared/PageHeader";
import { useQueryErrorBoundary } from "../../shared/queryErrorBoundary";
import StatusLabel from "../../shared/StatusLabel";
import { cn } from "@/lib/utils";
import AwsConnectionStatus, { environmentAWS, InfoNote, listed, useFocusOnMount, useHandoff } from "./AwsConnectionStatus";
import type { EnvironmentAWS } from "./AwsConnectionStatus";
import ConnectAwsForm from "./ConnectAwsForm";
import { stackTemplateLabel } from "./stackWorkflow";

// Where setting AWS up by hand is written down, on the default branch, so
// the link holds before and after a release.
const BY_HAND_DOCS = "https://github.com/openplanhq/openplan/blob/HEAD/docs/workload-identity.md";

/**
 * /stacks/:stackId/cloud-credentials: how every template in a stack signs in
 * to AWS. Nothing connected, roles set by hand in its Environment, the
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
  const handoff = useHandoff();
  const [connecting, setConnecting] = useState(false);
  // Set once the person changes something here, so the view that follows
  // takes focus rather than leave it on a button that went away.
  const [moved, setMoved] = useState(false);
  const connection = get.data;
  // The form is for starting one; once one exists, coming back to an empty
  // page (a disconnect, a cancel) shows the page, not the form.
  if (connection && connecting) {
    setConnecting(false);
  }

  let content: ReactNode;
  if (!stackView || get.status === "pending" || (canManage && environment.status === "pending")) {
    content = <Card><LoadingLine>Loading cloud credentials…</LoadingLine></Card>;
  } else if (get.status === "error") {
    content = boundary ?? (
      <Card>
        <LoadError error={get.error} onRetry={() => void get.refetch()}>
          Something went wrong while loading the cloud credentials.
        </LoadError>
      </Card>
    );
  } else {
    // An Environment that failed to load says nothing: the page then shows
    // no notes about it, rather than hold the connection back.
    const aws = environmentAWS(environment.data ?? []);
    const startConnecting = () => {
      setMoved(true);
      setConnecting(true);
    };
    if (connection) {
      content = (
        <Card>
          <AwsConnectionStatus
            owner={owner}
            connection={connection}
            name={stackName}
            who={`Every template in ${stackName}`}
            canManage={canManage}
            handoff={handoff}
            notes={<WinningEntries aws={aws} stackName={stackName} />}
            focusOnMount={moved}
            onChange={() => setMoved(true)}
          >
            {connection.status === "connected" && stackView.templates.length > 0 && (
              <TemplateConnections stackId={stackId} templates={stackView.templates} connection={connection} />
            )}
          </AwsConnectionStatus>
        </Card>
      );
    } else if (connecting) {
      content = (
        <Card>
          <ConnectAwsForm
            owner={owner}
            heading="Connect AWS"
            scope={`For every template in ${stackName}, and any added later.`}
            registered={aws.handSet !== null}
            issuer={stackView.templates.find((stackTemplate) => stackTemplate.workload_identity)?.workload_identity?.issuer ?? ""}
            notes={<FormNotes aws={aws} stackName={stackName} />}
            handoff={handoff}
            onStart={() => setMoved(true)}
            onCancel={() => setConnecting(false)}
          />
        </Card>
      );
    } else if (aws.handSet) {
      content = (
        <Card>
          <HandSet stackId={stackId} stackName={stackName} roles={aws.handSet} winning={aws.roles.length > 0} onConnect={startConnecting} focusOnMount={moved} />
        </Card>
      );
    } else {
      content = <NotConnected stackName={stackName} canManage={canManage} onConnect={startConnecting} focusOnMount={moved} />;
    }
  }

  return (
    <section className="mx-auto max-w-260">
      <PageHeader
        title="Cloud credentials"
        trail={[
          { label: "Stacks", to: "/stacks" },
          { label: stackName, to: `/stacks/${stackId}` }
        ]}
      />
      {content}
    </section>
  );
}

/** The page's card, as Environment and Access draw theirs. */
function Card({ children }: { children: ReactNode }) {
  return <div className="rounded-panel border bg-card px-7 pt-6 pb-7">{children}</div>;
}

function NotConnected({ stackName, canManage, onConnect, focusOnMount }: { stackName: string; canManage: boolean; onConnect: () => void; focusOnMount: boolean }) {
  const connectRef = useFocusOnMount<HTMLButtonElement>(focusOnMount);
  return (
    <EmptyState
      variant="page"
      icon={Cloud}
      titleAs="h2"
      title={`${stackName} isn't connected to AWS`}
      description={`Plans in ${stackName} then sign in to AWS with a read role and applies with a write role, each for the length of the run. openplan keeps no AWS key.`}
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

/** A stack whose Environment signs in with roles by itself: they're shown, and Connect AWS is still offered. */
function HandSet({
  stackId,
  stackName,
  roles,
  winning,
  onConnect,
  focusOnMount
}: {
  stackId: string;
  stackName: string;
  roles: NonNullable<EnvironmentAWS["handSet"]>;
  /** Whether its phase roles will win over a connection. */
  winning: boolean;
  onConnect: () => void;
  focusOnMount: boolean;
}) {
  const connectRef = useFocusOnMount<HTMLButtonElement>(focusOnMount);
  return (
    <section aria-labelledby="hand-set-aws" className="flex flex-col gap-7">
      <div className="flex items-start justify-between gap-6">
        <div className="flex flex-col gap-1.5">
          <h2 id="hand-set-aws" className="text-section-title">
            AWS
          </h2>
          <StatusLabel icon={KeyRound} tone="settled" className="self-start">
            signs in with roles set by hand in the Environment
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
          Entries in {stackName}'s{" "}
          <Link to={`/stacks/${stackId}/environment`} className="font-medium text-primary hover:underline">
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
          {entry.value ? <span className="block font-mono">{entry.value}</span> : <span className="block text-muted-foreground">a secret</span>}
          <span className="block text-muted-foreground">
            from <Code>{entry.name}</Code>
          </span>
        </>
      )}
    </Detail>
  );
}

/** What in the stack's Environment wins over a connection, said before connecting. */
function FormNotes({ aws, stackName }: { aws: EnvironmentAWS; stackName: string }) {
  return (
    <>
      {aws.keys && (
        <InfoNote>
          {stackName}'s Environment has <Code>AWS_ACCESS_KEY_ID</Code>. While it's there, runs keep using those keys ahead of the roles.
        </InfoNote>
      )}
      {aws.roles.length > 0 && (
        <InfoNote>
          {stackName}'s Environment sets {listed(aws.roles.map((name) => <Code key={name}>{name}</Code>))}. While{" "}
          {aws.roles.length === 1 ? "it's" : "they're"} there, runs keep using {aws.roles.length === 1 ? "that role" : "those roles"} ahead of these.
        </InfoNote>
      )}
    </>
  );
}

/** What in the stack's Environment wins over a connected connection: information only (the owner's call). */
function WinningEntries({ aws, stackName }: { aws: EnvironmentAWS; stackName: string }) {
  const names = [...(aws.keys ? ["AWS_ACCESS_KEY_ID"] : []), ...aws.roles];
  if (names.length === 0) {
    return null;
  }
  return (
    <InfoNote>
      Runs use {listed(names.map((name) => <Code key={name}>{name}</Code>))} from {stackName}'s Environment, which {names.length === 1 ? "takes" : "take"} precedence over these
      roles.
    </InfoNote>
  );
}

// "its own connection", the widest word, plus the cell's padding; an account
// is 12 mono digits. The template's name takes what is left.
const SIGNS_IN_WIDTH = "w-36";
const ACCOUNT_WIDTH = "w-32";

/** Which connection each template in the stack signs in with: this one, or its own. */
function TemplateConnections({ stackId, templates, connection }: { stackId: string; templates: StackTemplate[]; connection: AWSConnection }) {
  return (
    <section aria-labelledby="aws-templates" className="flex flex-col gap-3">
      <h3 id="aws-templates" className="text-section-title">
        Templates
      </h3>
      <DataTable columns={[undefined, SIGNS_IN_WIDTH, ACCOUNT_WIDTH]} headings={["Template", "Signs in with", "Account"]} cellClass={metaCellClass}>
        {templates.map((stackTemplate) => (
          <TemplateConnectionRow key={stackTemplate.id} stackId={stackId} stackTemplate={stackTemplate} connection={connection} />
        ))}
      </DataTable>
    </section>
  );
}

function TemplateConnectionRow({ stackId, stackTemplate, connection }: { stackId: string; stackTemplate: StackTemplate; connection: AWSConnection }) {
  const tenantID = useTenantID();
  const own = useAwsConnectionQuery(tenantID, { scope: "stack-templates", id: stackTemplate.id });
  // A template's own connection wins once connected; waiting, it signs in
  // nothing, so the stack's still does. Until it is read, nothing is said.
  const signsInWith = own.status !== "success" ? null : own.data?.status === "connected" ? own.data : connection;
  const label = stackTemplateLabel(stackTemplate);
  return (
    <TableRow className="h-12 border-divider hover:bg-transparent">
      <TableCell className={metaCellClass}>
        <Link to={`/stacks/${stackId}/templates/${stackTemplate.id}`} title={label} className="block truncate font-mono text-foreground hover:text-primary hover:underline focus-visible:-outline-offset-2">
          {label}
        </Link>
      </TableCell>
      <TableCell className={metaCellClass}>{signsInWith && (signsInWith === connection ? "this connection" : "its own connection")}</TableCell>
      <TableCell className={cn(metaCellClass, "font-mono text-muted-foreground")}>{signsInWith?.account_id}</TableCell>
    </TableRow>
  );
}
