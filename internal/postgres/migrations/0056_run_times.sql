-- A run's times follow its lifecycle (#826): it has a creation time from the
-- moment it is stored, and a completion time exactly while its status is
-- final. Every writer already keeps to this; the schema now holds it too.
--
-- created_at began as 0001's started_at, nullable because a run used to be
-- stored before it started, so the run lists sorted nulls last. Rows older
-- code left without a time are put right rather than refused, since nothing
-- was damaged: a run with no creation time takes its completion time, or now;
-- a finished run with no completion time takes its creation time, the
-- earliest it can have finished; a run still in flight loses a completion time
-- it can't have. Every run has been stored with its creation time since the
-- first commit, so only a hand-written row lacks both times: it sorted as its
-- install's oldest run, and now sorts as the newest.

update template_runs set created_at = coalesce(completed_at, now())
where created_at is null;

update template_runs set completed_at = created_at
where completed_at is null and status in ('completed', 'failed', 'canceled');

update template_runs set completed_at = null
where completed_at is not null and status not in ('completed', 'failed', 'canceled');

-- The final statuses must stay equal to domain.TemplateRunStatus.Terminal.
alter table template_runs
	alter column created_at set default now(),
	alter column created_at set not null,
	add constraint template_runs_completed_at_check
		check ((status in ('completed', 'failed', 'canceled')) = (completed_at is not null));
