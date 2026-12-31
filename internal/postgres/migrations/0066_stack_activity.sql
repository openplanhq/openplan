-- When each stack was last active, for the stacks list, which puts the latest
-- first. A run of one of its templates counts, and a change to one: added, given
-- other variables, or moved to another revision.
--
-- It is a table of its own, not a column on stacks: that row has three indexes,
-- which every update would write to, and a run would hold it locked while it
-- does its other writes. Triggers keep it, so no write of a run or a template
-- can forget to.

create table stack_activity (
	stack_id text primary key references stacks (id) on delete cascade,
	tenant_id text not null,
	last_activity text not null,
	last_activity_at timestamptz not null,
	constraint stack_activity_last_activity_check check (last_activity in ('created', 'changed', 'ran'))
);

create index stack_activity_tenant_id_last_activity_at_stack_id_idx
	on stack_activity (tenant_id, last_activity_at desc, stack_id desc);

-- At most one write a second for the same activity, so a stack with hundreds of
-- runs changing at once costs one row write a second, not hundreds. A time ahead
-- of the clock, left by one that was set back, is written over at once.
create function touch_stack_activity(touched_stack_id text, activity text) returns void language sql as $$
	update stack_activity
	set last_activity = activity, last_activity_at = clock_timestamp()
	where stack_id = touched_stack_id
		and (last_activity <> activity
			or clock_timestamp() - last_activity_at not between interval '0' and interval '1 second')
$$;

create function stack_created() returns trigger language plpgsql as $$
begin
	insert into stack_activity (stack_id, tenant_id, last_activity, last_activity_at)
	values (new.id, new.tenant_id, 'created', new.created_at);
	return null;
end $$;

-- A retried write sets the status a run already has, which is no activity.
create function stack_ran() returns trigger language plpgsql as $$
begin
	if tg_op = 'INSERT' or old.status <> new.status then
		perform touch_stack_activity((select stack_id from stack_templates where id = new.stack_template_id), 'ran');
	end if;
	return null;
end $$;

-- Deleting a registered template blanks the revision of the installs of it that
-- were destroyed, through their foreign key, which changes no stack.
create function stack_changed() returns trigger language plpgsql as $$
begin
	if new.lifecycle = 'destroyed' then
		return null;
	end if;
	if tg_op = 'INSERT'
		or (old.desired_template_revision_id, old.desired_config_json)
			is distinct from (new.desired_template_revision_id, new.desired_config_json) then
		perform touch_stack_activity(new.stack_id, 'changed');
	end if;
	return null;
end $$;

create trigger stack_created after insert on stacks
	for each row execute function stack_created();

-- Deferred to the commit, so the stack's row is locked last, and only while that
-- happens. Locked as they write, a run and a change to its template would take
-- that row and the template's in opposite orders, and deadlock.
create constraint trigger stack_ran after insert or update of status on template_runs
	deferrable initially deferred for each row execute function stack_ran();
create constraint trigger stack_changed after insert or update of desired_template_revision_id, desired_config_json on stack_templates
	deferrable initially deferred for each row execute function stack_changed();

-- Creating the triggers has locked runs and templates against writes until this
-- commits, so nothing falls between them and this. When a template changed was
-- never recorded, so a stack starts from its last run, or its creation.
insert into stack_activity (stack_id, tenant_id, last_activity, last_activity_at)
select s.id, s.tenant_id, case when ran.at is null then 'created' else 'ran' end, coalesce(ran.at, s.created_at)
from stacks s
left join (
	select st.stack_id, max(coalesce(r.completed_at, e.at, r.created_at)) as at
	from template_runs r
	join stack_templates st on st.id = r.stack_template_id
	left join lateral (
		select max(coalesce(x.finished_at, x.started_at)) as at
		from template_run_workflow_executions x
		where x.tenant_id = r.tenant_id and x.run_id = r.id
	) e on true
	group by st.stack_id
) ran on ran.stack_id = s.id
where s.deleted_at is null;
