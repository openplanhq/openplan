import { useId } from "react";
import type { ReactNode } from "react";
import type { WorkloadIdentity } from "../../api/types";
import { Breakable, piecesAfter } from "../../shared/breakAfter";
import CopyButton from "../../shared/CopyButton";

// The audience AWS STS expects. The api doesn't send one: a run reads
// OPENPLAN_AWS_WORKLOAD_IDENTITY_AUDIENCE from its merged Environment when it
// mints, so this shows the default and names the variable that replaces it.
const AWS_AUDIENCE = "sts.amazonaws.com";

/**
 * What an AWS trust policy names to trust this install's runs: the issuer,
 * the audience, and the subject of each phase's token. A policy that checks
 * the audience but not the subject trusts every run of every stack, so each
 * value is shown whole and can be copied exactly. It says nothing about
 * whether AWS auth is on: the stack's Environment can turn it on too, and
 * this tab doesn't read that.
 */
export default function WorkloadIdentitySection({ identity }: { identity: WorkloadIdentity }) {
  const headingId = useId();
  return (
    <section aria-labelledby={headingId} className="flex min-w-0 flex-col gap-3">
      <div className="flex flex-col gap-1">
        <h3 id={headingId} className="text-section-title">
          Workload identity
        </h3>
        {/* The one thing the values can't show: which variables put them to use. */}
        <p className="text-meta text-muted-foreground">
          Runs assume an AWS role with it once Variables set <Code>OPENPLAN_AWS_PROVIDER_AUTH</Code> to <Code>true</Code> and name the role:{" "}
          <Code>OPENPLAN_AWS_PLAN_ROLE_ARN</Code> and <Code>OPENPLAN_AWS_APPLY_ROLE_ARN</Code>, or <Code>OPENPLAN_AWS_RUN_ROLE_ARN</Code> for both.
        </p>
      </div>
      {/* A DetailList in one column: a subject runs past half the panel. */}
      <dl className="grid min-w-0 gap-y-4 rounded-lg border px-5 py-4">
        <Fact term="Issuer" value={identity.issuer} />
        <Fact term="Audience" value={AWS_AUDIENCE}>
          <Code>OPENPLAN_AWS_WORKLOAD_IDENTITY_AUDIENCE</Code> in Variables replaces it.
        </Fact>
        <Fact term="Plan subject" value={identity.plan_subject} />
        <Fact term="Apply subject" value={identity.apply_subject} />
      </dl>
    </section>
  );
}

/** A variable named inside a sentence. */
function Code({ children }: { children: string }) {
  return <span className="font-mono text-code-foreground">{children}</span>;
}

/**
 * One value to copy: its term above it, the value whole in mono, wrapping only
 * after a ":" or "/" so a line never ends inside an id, and a copy button glued
 * to its last piece. The definition is named by its term, so a screen reader
 * moving through the values hears which one it is on. Without a clipboard
 * (plain http) there is no button, and the text is there to select.
 */
function Fact({ term, value, children }: { term: string; value: string; children?: ReactNode }) {
  const termId = useId();
  const pieces = piecesAfter(value, ":/");
  const last = pieces.pop() ?? "";
  return (
    <div className="flex min-w-0 flex-col gap-1">
      <dt id={termId} className="text-caption text-muted-foreground">
        {term}
      </dt>
      <dd aria-labelledby={termId} className="flex min-w-0 flex-col gap-1">
        <span className="font-mono text-meta wrap-anywhere">
          <Breakable pieces={pieces} />
          {pieces.length > 0 && <wbr />}
          <span className="whitespace-nowrap">
            {last}
            <CopyButton value={value} label={`Copy ${term.toLowerCase()}`} className="ml-1.5 align-middle" />
          </span>
        </span>
        {children && <span className="text-caption text-muted-foreground">{children}</span>}
      </dd>
    </div>
  );
}
