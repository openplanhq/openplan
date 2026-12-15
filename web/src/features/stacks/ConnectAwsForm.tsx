import { Copy, ExternalLink, LoaderCircle } from "lucide-react";
import { useId, useRef, useState } from "react";
import type { FormEvent, ReactNode } from "react";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { useAwsConnectionWrites, useAwsIdentityProviderQuery } from "../../api/queries";
import { ApiRequestError } from "../../api/client";
import { apiErrorMessage } from "../../api/problems";
import type { CredentialOwner, StartAWSConnectionRequest } from "../../api/types";
import { useTenantID } from "../../auth/useTenantID";
import BusyIcon from "../../shared/BusyIcon";
import { buttonClass } from "../../shared/buttonClass";
import ErrorLine from "../../shared/ErrorLine";
import Field from "../../shared/Field";
import { fieldLabelClass, inputClass, textareaClass } from "../../shared/fieldClass";
import { useFieldErrors } from "../../shared/useFieldErrors";
import { cn } from "@/lib/utils";
import type { Handoff } from "./AwsConnectionStatus";
import type { Race } from "./AwsConnectionStatus";
import { issuerHost, policyName, raceOf } from "./AwsConnectionStatus";

// AWS's own managed policies, the presets each role offers.
const READ_ONLY = "arn:aws:iam::aws:policy/ReadOnlyAccess";
const POWER_USER = "arn:aws:iam::aws:policy/PowerUserAccess";
const ADMINISTRATOR = "arn:aws:iam::aws:policy/AdministratorAccess";

type Role = "plan_policy_arns" | "apply_policy_arns";
const ROLES: Role[] = ["plan_policy_arns", "apply_policy_arns"];

// What a refusal says, in the form's words rather than the API's field
// names, on the field it is about: the account's box, a role's choice, or
// the box of its own ARNs (the role's key with "/own").
const BLANK_ACCOUNT = "Type the 12-digit AWS account ID";
const BAD_ACCOUNT = "An AWS account ID is 12 digits";
const UNPICKED: Record<Role, string> = { plan_policy_arns: "Pick what plans can do", apply_policy_arns: "Pick what applies can do" };
const NO_POLICY = "Add at least one policy ARN";
const TOO_MANY = "A role takes at most 10 policies, IAM's limit";

function badLines(lines: number[]): string {
  const named = lines.length === 1 ? `${lines[0]}` : `${lines.slice(0, -1).join(", ")} and ${lines[lines.length - 1]}`;
  return lines.length === 1
    ? `Line ${named} isn't an IAM policy ARN, such as ${READ_ONLY}`
    : `Lines ${named} aren't IAM policy ARNs, such as ${READ_ONLY}`;
}

/**
 * The API's field errors as the form says them, keyed by where they go.
 * own says which roles were sent as typed ARNs; sentLines, the line each
 * sent ARN came from. A pointer the form doesn't know keeps the API's words.
 */
function refusalsOf(error: unknown, own: Record<Role, boolean>, sentLines: Record<Role, number[]>): Record<string, string> {
  const found: Record<string, string> = {};
  if (!(error instanceof ApiRequestError)) {
    return found;
  }
  const lines: Record<Role, number[]> = { plan_policy_arns: [], apply_policy_arns: [] };
  for (const { pointer = "", issue, detail } of error.errors) {
    if (pointer === "#/account_id") {
      found.account_id ??= issue === "required" ? BLANK_ACCOUNT : BAD_ACCOUNT;
    }
    for (const role of ROLES) {
      const where = own[role] ? `${role}/own` : role;
      if (pointer === `#/${role}`) {
        found[where] ??= issue === "required" ? (own[role] ? NO_POLICY : UNPICKED[role]) : issue === "invalid" ? TOO_MANY : detail;
      }
      const index = pointer.startsWith(`#/${role}/`) ? Number(pointer.slice(role.length + 3)) : NaN;
      if (!Number.isNaN(index)) {
        lines[role].push(sentLines[role][index]);
      }
    }
  }
  for (const role of ROLES) {
    if (lines[role].length > 0) {
      found[`${role}/own`] ??= badLines(lines[role]);
    }
  }
  return found;
}

/** One typed ARN, with the line it sits on, so a refusal of it lands on that line. */
interface TypedPolicy {
  arn: string;
  line: number;
}

// One ARN per line; blank lines and the spaces a paste brings are dropped.
function typedPolicies(text: string): TypedPolicy[] {
  return text
    .split("\n")
    .map((line, index) => ({ arn: line.trim(), line: index + 1 }))
    .filter((policy) => policy.arn !== "");
}

/**
 * Connect AWS: the account, what plans and applies may do there, and what
 * AWS will create. Open AWS starts the connection and opens AWS's
 * quick-create page with every value filled in; Copy link starts it and
 * copies that page's address for someone who holds the IAM rights. Either
 * way the waiting view replaces the form.
 *
 * Whether AWS registers openplan's identity provider is left to the server,
 * unless the person ticks or unticks the box, or the page ticks it: over
 * roles set by hand, or for an account where a connection was confirmed,
 * which the page asks the server about once the account is 12 digits, so
 * "AWS will create" says what the link will.
 */
export default function ConnectAwsForm({
  owner,
  heading,
  headingLevel = 2,
  scope,
  account: knownAccount = "",
  registered: registeredAtStart,
  registeredIn = [],
  issuer,
  notes,
  handoff,
  onStart,
  onRace,
  onCancel
}: {
  owner: CredentialOwner;
  heading: string;
  headingLevel?: 2 | 3;
  /** Who the connection signs in, under the heading. */
  scope: string;
  /** The account to start with, such as the stack's connection's. */
  account?: string;
  /** Starts "already registered" ticked: roles set by hand mean a provider exists. */
  registered: boolean;
  /** Accounts with a confirmed connection: "already registered" ticks for them. */
  registeredIn?: string[];
  /** openplan's issuer, "" when the page doesn't know it. */
  issuer: string;
  /** What the scope's Environment sets that will win over the roles. */
  notes?: ReactNode;
  handoff: Handoff;
  /** Called as the person starts the connection, before the answer. */
  onStart: () => void;
  /** Says what a start that lost to someone else's found. */
  onRace: (race: Race) => void;
  onCancel: () => void;
}) {
  const id = useId();
  const tenantID = useTenantID();
  const { start } = useAwsConnectionWrites(tenantID, owner);
  const { errors, set, clear } = useFieldErrors("#/");
  const [account, setAccount] = useState(knownAccount);
  // The person's tick, once they make one.
  const [ticked, setTicked] = useState<boolean | null>(null);
  const [plan, setPlan] = useState<"preset" | "own">("preset");
  const [planOwn, setPlanOwn] = useState("");
  const [apply, setApply] = useState<"" | "power" | "admin" | "own">("");
  const [applyOwn, setApplyOwn] = useState("");
  const [pending, setPending] = useState<"open" | "copy" | null>(null);
  // The lines each sent ARN came from, so a refusal of the second ARN sent
  // names the line it is on, blank lines included.
  const sentLines = useRef<Record<Role, number[]>>({ plan_policy_arns: [], apply_policy_arns: [] });

  const planPolicies: TypedPolicy[] = plan === "own" ? typedPolicies(planOwn) : [{ arn: READ_ONLY, line: 0 }];
  const applyPolicies: TypedPolicy[] =
    apply === "own" ? typedPolicies(applyOwn) : apply === "" ? [] : [{ arn: apply === "power" ? POWER_USER : ADMINISTRATOR, line: 0 }];
  const shownAccount = account.replace(/[\s-]/g, "");
  // Until it answers, or if it fails, the box stays as it was and the
  // server decides as the connection starts.
  const serverKnows = useAwsIdentityProviderQuery(tenantID, owner, shownAccount).data?.registered === true;
  const registered = ticked ?? (registeredAtStart || registeredIn.includes(shownAccount) || serverKnows);
  const createsProvider = !registered;

  const own: Record<Role, boolean> = { plan_policy_arns: plan === "own", apply_policy_arns: apply === "own" };
  // A role's errors go when its choice or its own ARNs change; another
  // field's stay until that field changes.
  const clearRole = (role: Role) => {
    clear(role);
    clear(`${role}/own`);
  };

  // What the form can tell before sending: nothing typed, nothing picked.
  const unfinished = () => {
    const found: Record<string, string> = {};
    if (account.trim() === "") found.account_id = BLANK_ACCOUNT;
    if (apply === "") found.apply_policy_arns = UNPICKED.apply_policy_arns;
    if (plan === "own" && planPolicies.length === 0) found["plan_policy_arns/own"] = NO_POLICY;
    if (apply === "own" && applyPolicies.length === 0) found["apply_policy_arns/own"] = NO_POLICY;
    return found;
  };

  const go = async (action: "open" | "copy") => {
    if (pending) return;
    const missing = unfinished();
    set(missing);
    if (Object.keys(missing).length > 0) return;
    sentLines.current = { plan_policy_arns: planPolicies.map((policy) => policy.line), apply_policy_arns: applyPolicies.map((policy) => policy.line) };
    const body: StartAWSConnectionRequest = {
      account_id: account,
      plan_policy_arns: planPolicies.map((policy) => policy.arn),
      apply_policy_arns: applyPolicies.map((policy) => policy.arn),
      ...(ticked !== null || registered ? { create_identity_provider: createsProvider } : {})
    };
    setPending(action);
    onStart();
    try {
      const link = (await start.mutateAsync(body)).quick_create_url;
      if (link && action === "open") {
        handoff.open(link);
      } else if (link) {
        await handoff.copy(link);
      }
    } catch (error) {
      const race = raceOf("start", error);
      if (race) {
        onRace(race);
      } else {
        set(refusalsOf(error, own, sentLines.current));
      }
    } finally {
      setPending(null);
    }
  };

  /** A role's refusals: one for its choice as a whole, one for the box of its own ARNs. */
  const refusals = (role: Role) => ({ choice: errors[role], lines: errors[`${role}/own`] });

  // Field errors are on their fields, and a lost race is the page's notice.
  const summary = start.isError && raceOf("start", start.error) === null
    ? apiErrorMessage(start.error, "Something went wrong while starting the connection.", (pointer) => /^#\/(account_id|plan_policy_arns|apply_policy_arns)(\/|$)/.test(pointer))
    : "";
  const Heading = headingLevel === 3 ? "h3" : "h2";

  return (
    <form
      noValidate
      className="flex flex-col gap-7"
      onSubmit={(event: FormEvent) => {
        event.preventDefault();
        void go("open");
      }}
    >
      <div className="flex flex-col gap-1">
        <Heading className="text-section-title">{heading}</Heading>
        <p className="text-meta text-muted-foreground">{scope}</p>
      </div>

      <div className="flex flex-col gap-3">
        <Field id={`${id}-account`} label="AWS account ID" error={errors.account_id} liveError className="w-80">
          {(control) => (
            <Input
              {...control}
              autoFocus
              inputMode="numeric"
              autoComplete="off"
              spellCheck={false}
              value={account}
              onChange={(event) => {
                setAccount(event.target.value);
                clear("account_id");
              }}
              className={inputClass}
            />
          )}
        </Field>
        <label className="flex items-start gap-2.5 text-body">
          <input
            type="checkbox"
            className={choiceClass}
            checked={registered}
            onChange={(event) => setTicked(event.target.checked)}
          />
          openplan is already registered in this account
        </label>
      </div>

      <div className="grid grid-cols-2 gap-8">
        <RoleChoice legend="Plan can" refusal={refusals("plan_policy_arns")} own={plan === "own"} ownValue={planOwn} id={`${id}-plan`}
          onOwnChange={(value) => {
            setPlanOwn(value);
            clearRole("plan_policy_arns");
          }}
        >
          {(["preset", "own"] as const).map((choice) => (
            <Choice
              key={choice}
              name={`${id}-plan`}
              checked={plan === choice}
              onChange={() => {
                setPlan(choice);
                clearRole("plan_policy_arns");
              }}
              label={choice === "preset" ? "Read everything" : "Use our own policies"}
              policy={choice === "preset" ? "ReadOnlyAccess" : undefined}
            />
          ))}
        </RoleChoice>
        <RoleChoice legend="Apply can" refusal={refusals("apply_policy_arns")} own={apply === "own"} ownValue={applyOwn} id={`${id}-apply`}
          onOwnChange={(value) => {
            setApplyOwn(value);
            clearRole("apply_policy_arns");
          }}
        >
          {APPLY_CHOICES.map(({ choice, label, policy }) => (
            <Choice
              key={choice}
              name={`${id}-apply`}
              checked={apply === choice}
              onChange={() => {
                setApply(choice);
                clearRole("apply_policy_arns");
              }}
              label={label}
              policy={policy}
            />
          ))}
        </RoleChoice>
      </div>

      <div className="flex flex-col gap-2.5">
        <p className={fieldLabelClass}>AWS will create{shownAccount !== "" && `, in ${shownAccount}`}</p>
        {/* The roles' names are openplan's to choose, once it starts the
            connection; until then each role is named by what it may do. */}
        <dl className="rounded-lg border text-meta">
          {createsProvider && <CreatedRow term="Identity provider">{issuer ? issuerHost(issuer) : "openplan's issuer"}</CreatedRow>}
          <CreatedRow term="Plan role">{planPolicies.map((policy) => policyName(policy.arn)).join(", ")}</CreatedRow>
          <CreatedRow term="Apply role">{applyPolicies.map((policy) => policyName(policy.arn)).join(", ")}</CreatedRow>
        </dl>
        <p className="text-meta text-muted-foreground">
          {issuer ? (
            <>
              AWS fetches openplan's signing keys from <span className="font-mono text-code-foreground">{issuer}</span>, so that address must be reachable from the
              internet.
            </>
          ) : (
            "AWS fetches openplan's signing keys, so openplan's issuer must be reachable from the internet."
          )}
        </p>
      </div>

      {notes}

      <div className="flex flex-col gap-2.5 border-t border-divider pt-5">
        <div className="flex flex-wrap items-center gap-2">
          <button type="submit" className={buttonClass("primary", "lg")} aria-disabled={pending ? "true" : undefined}>
            Open AWS to create the roles
            {pending === "open" ? (
              <LoaderCircle data-icon="inline-end" aria-hidden="true" className="animate-spin" />
            ) : (
              <ExternalLink data-icon="inline-end" aria-hidden="true" />
            )}
            <span className="sr-only"> (opens in a new tab)</span>
          </button>
          {handoff.canCopy && (
            <button type="button" className={buttonClass("outline", "lg")} aria-disabled={pending ? "true" : undefined} onClick={() => void go("copy")}>
              <BusyIcon busy={pending === "copy"} icon={Copy} />
              Copy link
            </button>
          )}
          <button type="button" className={cn(buttonClass("subtle", "lg"), "text-foreground")} onClick={onCancel}>
            Cancel
          </button>
        </div>
        {summary !== "" && <ErrorLine>{summary}</ErrorLine>}
        {handoff.canCopy && <p className="text-meta text-muted-foreground">No IAM rights in this account? Copy the link for someone who has them.</p>}
      </div>
    </form>
  );
}

// What applies may do: AWS's two presets, or the person's own policies.
const APPLY_CHOICES = [
  { choice: "power", label: "Change everything but IAM", policy: "PowerUserAccess" },
  { choice: "admin", label: "Change everything", policy: "AdministratorAccess" },
  { choice: "own", label: "Use our own policies", policy: undefined }
] as const;

// A native radio or checkbox in the primary colour, its focus the ring every
// control has, set on the first line of its label.
const choiceClass = "mt-0.5 size-4 shrink-0 accent-primary focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring";

/** What one role may do: its presets, and its own ARNs when that is the pick. */
function RoleChoice({
  id,
  legend,
  refusal,
  own,
  ownValue,
  onOwnChange,
  children
}: {
  id: string;
  legend: string;
  refusal: { choice?: string; lines?: string };
  own: boolean;
  ownValue: string;
  onOwnChange: (value: string) => void;
  children: ReactNode;
}) {
  return (
    <fieldset aria-describedby={refusal.choice ? `${id}-error` : undefined} className="flex min-w-0 flex-col gap-3">
      <legend className={cn(fieldLabelClass, "mb-3")}>{legend}</legend>
      {children}
      {own && (
        <Field
          id={`${id}-own`}
          label={<span className="font-normal text-muted-foreground">Policy ARNs, one per line</span>}
          error={refusal.lines}
          liveError
          className="pl-6.5"
        >
          {(control) => (
            <Textarea
              {...control}
              rows={2}
              autoComplete="off"
              spellCheck={false}
              value={ownValue}
              onChange={(event) => onOwnChange(event.target.value)}
              className={textareaClass}
            />
          )}
        </Field>
      )}
      {refusal.choice && <ErrorLine id={`${id}-error`}>{refusal.choice}</ErrorLine>}
    </fieldset>
  );
}

function Choice({ name, checked, onChange, label, policy }: { name: string; checked: boolean; onChange: () => void; label: string; policy?: string }) {
  return (
    <label className="flex items-start gap-2.5">
      <input type="radio" name={name} className={choiceClass} checked={checked} onChange={onChange} />
      <span className="flex flex-col gap-0.5">
        <span className="text-body">{label}</span>
        {policy && <span className="font-mono text-caption text-muted-foreground">{policy}</span>}
      </span>
    </label>
  );
}

function CreatedRow({ term, children }: { term: string; children: string }) {
  return (
    <div className="flex min-h-11 items-center gap-4 border-b border-divider px-4 py-2.5 last:border-b-0">
      <dt className="w-40 shrink-0 text-muted-foreground">{term}</dt>
      <dd className="min-w-0 font-mono wrap-anywhere">{children}</dd>
    </div>
  );
}
