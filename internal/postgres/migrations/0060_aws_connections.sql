-- One AWS connection per stack, and per install connected on its own (#846).
-- Shaped like scoped_credentials (0010): exactly one owner, and the
-- connection goes when its owner does, so nothing orphaned reaches a run.
create table aws_connections (
	id text primary key,
	tenant_id text not null,
	stack_id text references stacks(id) on delete cascade,
	stack_template_id text references stack_templates(id) on delete cascade,
	account_id text not null check (account_id ~ '^[0-9]{12}$'),
	cloudformation_stack text not null,
	plan_role_name text not null,
	apply_role_name text not null,
	plan_policy_arns text[] not null check (cardinality(plan_policy_arns) between 1 and 10),
	apply_policy_arns text[] not null check (cardinality(apply_policy_arns) between 1 and 10),
	create_identity_provider boolean not null,
	status text not null check (status in ('waiting', 'connected')),
	started_by text not null,
	started_at timestamptz not null,
	connected_by text,
	connected_at timestamptz,
	check ((stack_id is not null) <> (stack_template_id is not null)),
	-- Who confirmed it and when exist exactly when it is connected.
	check ((status = 'connected') = (connected_by is not null and connected_at is not null))
);

-- One connection per scope: a second start replaces a waiting one in place
-- (insert ... on conflict on these) and is refused beside a connected one.
create unique index aws_connections_stack_idx
on aws_connections (tenant_id, stack_id)
where stack_id is not null;

create unique index aws_connections_template_idx
on aws_connections (tenant_id, stack_template_id)
where stack_template_id is not null;

-- Whether an account already has openplan's identity provider, asked on
-- every start.
create index aws_connections_connected_account_idx
on aws_connections (tenant_id, account_id)
where status = 'connected';
