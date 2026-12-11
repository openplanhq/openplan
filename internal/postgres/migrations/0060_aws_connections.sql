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
	plan_policy_arns text[] not null
		constraint aws_connections_plan_policies check (cardinality(plan_policy_arns) between 1 and 10 and array_position(plan_policy_arns, null) is null),
	apply_policy_arns text[] not null
		constraint aws_connections_apply_policies check (cardinality(apply_policy_arns) between 1 and 10 and array_position(apply_policy_arns, null) is null),
	create_identity_provider boolean not null,
	status text not null check (status in ('waiting', 'connected')),
	started_by text not null,
	started_at timestamptz not null,
	connected_by text,
	connected_at timestamptz,
	constraint aws_connections_one_owner check ((stack_id is not null) <> (stack_template_id is not null)),
	-- Who confirmed it and when exist exactly when it is connected, each on
	-- its own, so a half-confirmed row can't be stored.
	constraint aws_connections_connected_by check ((status = 'connected') = (connected_by is not null)),
	constraint aws_connections_connected_at check ((status = 'connected') = (connected_at is not null))
);

-- One connection per scope: a second start replaces a waiting one in place
-- (insert ... on conflict on these) and is refused beside a connected one.
create unique index aws_connections_stack_idx
on aws_connections (tenant_id, stack_id)
where stack_id is not null;

create unique index aws_connections_template_idx
on aws_connections (tenant_id, stack_template_id)
where stack_template_id is not null;

-- The AWS accounts openplan knows hold its identity provider: written when a
-- connection in the account is confirmed, and never removed by a disconnect,
-- because the template keeps the provider in AWS when a connection's stack
-- is deleted (DeletionPolicy Retain). A start asks it whether to create one.
create table aws_identity_providers (
	tenant_id text not null,
	account_id text not null check (account_id ~ '^[0-9]{12}$'),
	recorded_at timestamptz not null,
	primary key (tenant_id, account_id)
);
