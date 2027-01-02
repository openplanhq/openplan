-- Every run that ends stops being the pending plan of the install it ran on,
-- found by the run's id (releaseRunPlan). The key on that column (0054) comes
-- with no index, so each run's end read every install there is: on a seeded
-- copy, all 200,000 rows and 12.6 ms a run, 0.07 ms with this (#1035). Partial,
-- because few installs have a plan pending at a time.
create index stack_templates_tenant_id_pending_plan_run_id_idx
	on stack_templates (tenant_id, pending_plan_run_id)
	where pending_plan_run_id is not null;
