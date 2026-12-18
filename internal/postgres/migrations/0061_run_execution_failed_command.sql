-- The Terraform command command_error came from, so a failed run names the
-- command it failed in without its page working that out from the logs
-- (#536). Empty with command_error, and on executions that failed before this
-- column existed: nothing is backfilled.
alter table template_run_workflow_executions add column failed_command text not null default '';
