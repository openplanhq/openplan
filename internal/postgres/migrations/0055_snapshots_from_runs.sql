-- An install's pending plan and last apply are the runs it points at (#825).
-- The revision and config each ran with are read from that run, which never
-- changes them after insert, instead of from copies kept beside the pointer:
-- the copies held nothing the run doesn't, and could only ever disagree with
-- it. 0015 kept the comparison on the install's row so the apply gate needs no
-- scan of run history; reading the run by its primary key keeps that.
--
-- Absence is the pointer being null, so the copies' nullable configs, which
-- told "never planned" from "planned with {}", go with them: a run's config is
-- never null.
alter table stack_templates
	drop column pending_plan_template_revision_id,
	drop column pending_plan_config_json,
	drop column last_applied_template_revision_id,
	drop column last_applied_config_json;
