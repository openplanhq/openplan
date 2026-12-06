-- What no query needs (#828).
--
-- The authorization outbox has had no reader or writer since the work queue
-- replaced it (0012 moved its last undelivered rows there).
drop table authorization_outbox;

-- Each of these covers nothing another index doesn't, and every insert and
-- update still paid to maintain it. A (tenant_id, id) index on a table whose
-- primary key is id: a lookup by id already finds its one row by the key.
drop index stacks_tenant_id_id_idx;
drop index stack_templates_tenant_id_id_idx;
drop index template_runs_tenant_id_id_idx;
drop index template_revisions_tenant_id_id_idx;
drop index templates_tenant_id_id_idx;
drop index template_syncs_tenant_id_id_idx;
drop index scoped_credentials_tenant_id_idx;

-- template_run_approvals' primary key is run_id.
drop index template_run_approvals_tenant_id_run_id_idx;

-- The leading columns of the primary key (tenant_id, run_id, run_phase, seq).
drop index template_run_logs_tenant_id_run_id_idx;

-- The leading columns of template_runs_run_number_idx (tenant_id,
-- stack_template_id, run_number).
drop index template_runs_tenant_id_stack_template_id_idx;
