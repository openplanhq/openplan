-- The step times of one load test step's runs, for summarize.mjs. step.sh
-- passes the runs' ids as :ids, comma separated, and reads the CSV back.
select run_id, step, status,
       extract(epoch from finished_at - started_at) as seconds
from template_run_step_executions
where run_id = any (string_to_array(:'ids', ','))
order by run_id, started_at;
