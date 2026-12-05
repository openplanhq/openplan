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

-- The drop loses nothing only while every copy is its run's. Every writer and
-- migration kept them so; a row that disagrees was edited by hand, and which
-- side is right is for the operator to say, so the upgrade stops on it.
do $$
declare
	disagreeing text;
begin
	select string_agg(st.id, ', ' order by st.id)
	into disagreeing
	from stack_templates st
	left join template_runs pending on pending.id = st.pending_plan_run_id
	left join template_runs applied on applied.id = st.last_applied_run_id
	where st.pending_plan_template_revision_id is distinct from pending.template_revision_id
		or st.pending_plan_config_json is distinct from pending.config_json
		or st.last_applied_template_revision_id is distinct from applied.template_revision_id
		or st.last_applied_config_json is distinct from applied.config_json;

	if disagreeing is not null then
		raise exception 'stack templates whose pending plan or last apply differs from its run; correct them before upgrading (#825): %', disagreeing;
	end if;
end $$;

alter table stack_templates
	drop column pending_plan_template_revision_id,
	drop column pending_plan_config_json,
	drop column last_applied_template_revision_id,
	drop column last_applied_config_json;
