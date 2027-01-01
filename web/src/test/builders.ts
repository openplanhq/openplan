import { ApiRequestError } from "../api/client";
import type { Me, StackCapabilities } from "../auth/types";
import type { ApiProblem, AttentionItem, AWSConnection, CredentialMetadata, PlanResourceChange, ProblemFieldError, StackListItem, StackTemplate, StackView, Template, TemplateRevision, TemplateRun, TemplateRunLog, TemplateVariable } from "../api/types";

// Builders for API shapes. Each fills every field with a neutral value, so a
// test names only the fields its claim depends on.

export function buildStackTemplate(overrides: Partial<StackTemplate> = {}): StackTemplate {
  return {
    id: "st-1",
    stack_id: "stack-1",
    key: "network",
    template_id: "tpl-1",
    desired_template_revision_id: "rev-1",
    last_applied_template_revision_id: "",
    source_ref: "main",
    repo_owner: "acme",
    repo_name: "infra",
    root_path: ".",
    workspace_name: "network",
    display_name: "",
    config: {},
    last_applied_run_id: "",
    pending_plan_run_id: "",
    plan_state: "none",
    live_state: "never",
    created_by: "user-1",
    lifecycle: "active",
    ...overrides
  };
}

export function buildRevision(overrides: Partial<TemplateRevision> = {}): TemplateRevision {
  return {
    id: "rev-1",
    tenant_id: "tenant-1",
    template_id: "tpl-1",
    repo_owner: "acme",
    repo_name: "infra",
    source_ref: "main",
    resolved_commit_sha: "0000000000000000000000000000000000000000",
    commit_subject: "",
    content_hash: "",
    root_path: ".",
    name: "network",
    description: "",
    tags: [],
    status: "active",
    created_at: "2026-03-14T05:21:00Z",
    in_latest_history: null,
    ...overrides
  };
}

export function buildVariable(name: string, overrides: Partial<TemplateVariable> = {}): TemplateVariable {
  return {
    template_revision_id: "rev-1",
    name,
    type_expression: "string",
    description: "",
    required: false,
    has_default: false,
    sensitive: false,
    has_validation: false,
    ...overrides
  };
}

export function buildRun(overrides: Partial<TemplateRun> = {}): TemplateRun {
  return {
    id: "run-1",
    tenant_id: "tenant-1",
    stack_template_id: "st-1",
    template_revision_id: "rev-1",
    operation: "plan",
    source_ref: "main",
    resolved_commit_sha: "0000000000000000000000000000000000000000",
    status: "completed",
    step: "",
    trigger_actor: "user-1",
    trigger_actor_display_name: "Ada",
    created_at: "2026-03-14T05:21:00Z",
    discarded_by: "",
    discarded_by_display_name: "",
    error_summary: "",
    command_error: "",
    failed_command: "",
    failed_command_line: "",
    run_number: 1,
    auto_approve: false,
    plan_summary: null,
    plan_changes: null,
    ...overrides
  };
}

/** One command's log in run-1's log list: a stored plan log unless overridden. */
export function buildRunLog(name: string, overrides: Partial<TemplateRunLog> = {}): TemplateRunLog {
  return {
    tenant_id: "tenant-1",
    run_id: "run-1",
    name,
    run_phase: "plan",
    seq: 1,
    command: "plan",
    command_line: "tofu plan",
    state: "complete",
    ...overrides
  };
}

export function buildAttention(kind: AttentionItem["kind"], overrides: Partial<AttentionItem> = {}): AttentionItem {
  return {
    kind,
    stack: { id: "stack-1", name: "Payments", slug: "payments" },
    stack_template: { id: "st-1", key: "network", workspace_name: "network", display_name: "", shares_name: false },
    run: null,
    ...overrides
  };
}

export function buildProblem(overrides: Partial<ApiProblem> = {}): ApiRequestError {
  return new ApiRequestError({ type: "about:blank", title: "Bad Request", status: 400, ...overrides });
}

export function buildFieldError(pointer: string, detail: string): ProblemFieldError {
  return { pointer, issue: "invalid", detail };
}

export function buildPlanChange(overrides: Partial<PlanResourceChange> = {}): PlanResourceChange {
  return {
    address: "aws_instance.web",
    previous_address: "",
    module_address: "",
    mode: "managed",
    type: "aws_instance",
    name: "web",
    provider_name: "registry.opentofu.org/hashicorp/aws",
    deposed: "",
    action: "update",
    create_before_destroy: false,
    action_reason: "",
    importing_id: "",
    replace_paths: null,
    before: {},
    after: {},
    ...overrides
  };
}

export function buildTemplate(overrides: Partial<Template> = {}): Template {
  return {
    id: "tpl-1",
    tenant_id: "tenant-1",
    repo_owner: "acme",
    repo_name: "infra",
    source_ref: "main",
    root_path: ".",
    name: "network",
    description: "",
    tags: [],
    latest_template_revision_id: "rev-1",
    // rev-1's commit, as buildRevision has it: a template with a revision
    // always has its commit.
    latest_commit_sha: "0000000000000000000000000000000000000000",
    latest_commit_subject: "",
    latest_sync: null,
    created_at: "2026-03-14T05:21:00Z",
    ...overrides
  };
}

/** A plain (not sensitive) entry unless sensitive is set; a secret comes back without its value. */
export function buildCredential(name: string, overrides: Partial<CredentialMetadata> = {}): CredentialMetadata {
  return {
    id: `cred-${name}`,
    name,
    scope: "stack",
    sensitive: false,
    value: "",
    created_at: "2026-03-14T05:21:00Z",
    ...overrides
  };
}

export function buildMe(overrides: Partial<Me> = {}): Me {
  return {
    sub: "user-1",
    display_name: "Ada",
    tenant_id: "tenant-1",
    global_capabilities: { can_create_stack: false, can_manage_templates: false, can_read_templates: false, can_manage_platform_access: false },
    ...overrides
  };
}

/** Someone whose role, on the platform or on some stack, lets them look and no more. */
export const viewer = buildMe({ global_capabilities: { can_create_stack: false, can_manage_templates: false, can_read_templates: true, can_manage_platform_access: false } });

/** Creates stacks and publishes templates, but doesn't manage platform access. */
export const editor = buildMe({ global_capabilities: { can_create_stack: true, can_manage_templates: true, can_read_templates: true, can_manage_platform_access: false } });
export const admin = buildMe({ global_capabilities: { can_create_stack: true, can_manage_templates: true, can_read_templates: true, can_manage_platform_access: true } });

export function buildStackView(capabilities: Partial<StackCapabilities> = {}, templates: StackTemplate[] = []): StackView {
  return {
    stack: {
      id: "stack-1",
      tenant_id: "tenant-1",
      name: "Payments",
      slug: "payments",
      slug_is_derived: true,
      tags: {},
      created_by: "user-1",
      created_at: "2026-03-14T05:21:00Z",
      effective_capabilities: { can_view: true, can_operate: false, can_approve: false, can_manage_access: false, ...capabilities }
    },
    templates
  };
}

/** A stack as the list of stacks has it: created on 14 March 2026, with
    nothing on it since. */
export function buildStackListItem(overrides: Partial<StackListItem> = {}): StackListItem {
  return {
    ...buildStackView().stack,
    applied_template_count: 0,
    activity: { kind: "created", at: "2026-03-14T05:00:00Z" },
    ...overrides
  };
}

/** Payments connected to AWS by Ada, its roles named as openplan names them;
    a waiting one has no confirmation and carries its quick-create link. */
export function buildAWSConnection(overrides: Partial<AWSConnection> = {}): AWSConnection {
  return {
    scope: "stack",
    status: "connected",
    account_id: "123456789012",
    cloudformation_stack: "openplan-payments-9526eddd",
    plan_role_name: "openplan-payments-9526eddd-plan",
    apply_role_name: "openplan-payments-9526eddd-apply",
    plan_role_arn: "arn:aws:iam::123456789012:role/openplan-payments-9526eddd-plan",
    apply_role_arn: "arn:aws:iam::123456789012:role/openplan-payments-9526eddd-apply",
    plan_policy_arns: ["arn:aws:iam::aws:policy/ReadOnlyAccess"],
    apply_policy_arns: ["arn:aws:iam::aws:policy/PowerUserAccess"],
    create_identity_provider: true,
    started_by: "user-1",
    started_by_display_name: "Ada",
    started_at: "2026-03-14T05:21:00Z",
    connected_by: "user-1",
    connected_by_display_name: "Ada",
    connected_at: "2026-03-14T05:25:00Z",
    ...overrides
  };
}
