import { useId } from "react";
import type { ReactNode } from "react";
import type { WorkloadIdentity } from "../../api/types";
import { Breakable, piecesAfter } from "../../shared/breakAfter";
import CopyButton from "../../shared/CopyButton";
import { Detail, DetailList } from "../../shared/DetailList";

// The audience AWS STS expects. The api doesn't send one: a run reads
// OPENPLAN_AWS_WORKLOAD_IDENTITY_AUDIENCE from its Environment, the stack's
// with the install's on top, when it mints, so this shows the default and
// names the variable that replaces it.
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
  const descriptionId = useId();
  return (
    <section aria-labelledby={headingId} aria-describedby={descriptionId} className="flex min-w-0 flex-col gap-3">
      <div className="flex flex-col gap-1">
        <h3 id={headingId} className="text-section-title">
          Workload identity
        </h3>
        {/* The one thing the values can't show: which variables put them to
            use. Either Environment can set them ("Variables" alone would
            read as the install's Terraform inputs). */}
        <p id={descriptionId} className="text-meta text-muted-foreground">
          Runs assume an AWS role with this identity when this install's or its stack's Environment sets <Code>OPENPLAN_AWS_PROVIDER_AUTH</Code> to{" "}
          <Code>true</Code> and names the role: <Code>OPENPLAN_AWS_PLAN_ROLE_ARN</Code> and <Code>OPENPLAN_AWS_APPLY_ROLE_ARN</Code>, or{" "}
          <Code>OPENPLAN_AWS_RUN_ROLE_ARN</Code> for both.
        </p>
      </div>
      {/* One column: a subject runs past half the panel. */}
      <DetailList columns={1}>
        <CopyableDetail term="Issuer" value={identity.issuer} />
        <CopyableDetail term="Audience" value={AWS_AUDIENCE}>
          <Code>OPENPLAN_AWS_WORKLOAD_IDENTITY_AUDIENCE</Code>, set here or on the stack, replaces it.
        </CopyableDetail>
        <CopyableDetail term="Plan subject" value={identity.plan_subject} />
        <CopyableDetail term="Apply subject" value={identity.apply_subject} />
      </DetailList>
    </section>
  );
}

/** A variable named inside a sentence. */
function Code({ children }: { children: string }) {
  return <span className="font-mono text-code-foreground">{children}</span>;
}

/**
 * One value to copy, whole in mono, wrapping only after a ":" or "/" so a line
 * never ends inside an id, with a copy button glued to its last piece and an
 * optional note under it. Without a clipboard (plain http) there is no button,
 * and the text is there to select.
 */
function CopyableDetail({ term, value, children }: { term: string; value: string; children?: ReactNode }) {
  const pieces = piecesAfter(value, ":/");
  const last = pieces.pop() ?? "";
  return (
    <Detail term={term}>
      <span className="block font-mono">
        <Breakable pieces={pieces} />
        {pieces.length > 0 && <wbr />}
        <span className="whitespace-nowrap">
          {last}
          <CopyButton value={value} label={`Copy ${term.toLowerCase()}`} className="ml-1.5 align-middle" />
        </span>
      </span>
      {children && <span className="mt-1 block text-caption text-muted-foreground">{children}</span>}
    </Detail>
  );
}
