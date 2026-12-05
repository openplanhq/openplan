-- Every reference between the app's rows is a foreign key (#48), so no row
-- can name another that doesn't exist.
--
-- Optional references used '' for "none", which a key can't check: Postgres
-- skips a null key but looks '' up like any id. They become null. The store
-- reads null back as '', so nothing above it changes.
--
-- Deleting a template removes its revisions, and with them what runs,
-- destroyed installs (which let go of their template, 0048), syncs and the
-- template itself still name. Those references are history, so they are set
-- null rather than refusing the delete. Everything else is restricted:
-- stacks, installs and runs are never deleted.
--
-- Rows written before this already name revisions and templates that a
-- delete removed; those references are cleared here, as the keys now would.
-- Any other reference to a missing row stops the upgrade with the key's own
-- error naming it: nothing deletes stacks, installs or runs, so that is
-- damage to look at, not history to clear.

alter table stack_templates
	alter column desired_template_revision_id drop not null,
	alter column desired_template_revision_id drop default,
	alter column last_applied_template_revision_id drop not null,
	alter column last_applied_template_revision_id drop default,
	alter column pending_plan_template_revision_id drop not null,
	alter column pending_plan_template_revision_id drop default,
	alter column last_applied_run_id drop not null,
	alter column last_applied_run_id drop default,
	alter column pending_plan_run_id drop not null,
	alter column pending_plan_run_id drop default;

alter table template_runs
	alter column template_revision_id drop not null,
	alter column template_revision_id drop default,
	alter column template_id drop not null,
	alter column template_id drop default;

alter table templates
	alter column latest_template_revision_id drop not null,
	alter column latest_template_revision_id drop default;

alter table template_syncs
	alter column template_revision_id drop not null,
	alter column template_revision_id drop default;

-- A revision always belongs to a template; its '' default could only ever be
-- refused by its key.
alter table template_revisions
	alter column template_id drop default;

-- A reference to what deleting a template removes is kept only while it
-- resolves, which also turns '' into null. The rest only lose their ''.
update stack_templates set
	template_id = nullif(template_id, ''),
	desired_template_revision_id = (select v.id from template_revisions v where v.id = stack_templates.desired_template_revision_id),
	last_applied_template_revision_id = (select v.id from template_revisions v where v.id = stack_templates.last_applied_template_revision_id),
	pending_plan_template_revision_id = (select v.id from template_revisions v where v.id = stack_templates.pending_plan_template_revision_id),
	last_applied_run_id = nullif(last_applied_run_id, ''),
	pending_plan_run_id = nullif(pending_plan_run_id, '');

update template_runs set
	template_revision_id = (select v.id from template_revisions v where v.id = template_runs.template_revision_id),
	template_id = (select t.id from templates t where t.id = template_runs.template_id);

update templates set
	latest_template_revision_id = (select v.id from template_revisions v where v.id = templates.latest_template_revision_id);

update template_syncs set
	template_revision_id = (select v.id from template_revisions v where v.id = template_syncs.template_revision_id);

alter table stack_templates
	add constraint stack_templates_stack_id_fkey
		foreign key (stack_id) references stacks (id) on delete restrict,
	add constraint stack_templates_desired_template_revision_id_fkey
		foreign key (desired_template_revision_id) references template_revisions (id) on delete set null,
	add constraint stack_templates_last_applied_template_revision_id_fkey
		foreign key (last_applied_template_revision_id) references template_revisions (id) on delete set null,
	add constraint stack_templates_pending_plan_template_revision_id_fkey
		foreign key (pending_plan_template_revision_id) references template_revisions (id) on delete set null,
	add constraint stack_templates_last_applied_run_id_fkey
		foreign key (last_applied_run_id) references template_runs (id) on delete restrict,
	add constraint stack_templates_pending_plan_run_id_fkey
		foreign key (pending_plan_run_id) references template_runs (id) on delete restrict;

alter table template_runs
	add constraint template_runs_stack_template_id_fkey
		foreign key (stack_template_id) references stack_templates (id) on delete restrict,
	add constraint template_runs_template_revision_id_fkey
		foreign key (template_revision_id) references template_revisions (id) on delete set null,
	add constraint template_runs_template_id_fkey
		foreign key (template_id) references templates (id) on delete set null;

alter table templates
	add constraint templates_latest_template_revision_id_fkey
		foreign key (latest_template_revision_id) references template_revisions (id) on delete set null;

alter table template_syncs
	add constraint template_syncs_template_revision_id_fkey
		foreign key (template_revision_id) references template_revisions (id) on delete set null;

-- The two keys 0037 added without checking the rows before it. An install's
-- '' is null now; a revision written before 0006, with no template, stops the
-- upgrade here like any other reference to a missing row.
alter table stack_templates validate constraint stack_templates_template_id_fkey;
alter table template_revisions validate constraint template_revisions_template_id_fkey;
