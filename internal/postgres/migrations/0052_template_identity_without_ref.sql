-- A template is its repository and root path, not its ref (#747): registering
-- another branch of a registered path syncs that branch into the template as
-- revisions, instead of making a second template beside it.
--
-- Templates that already share a repository and root path are not merged:
-- before 1.0 an install may need hand work rather than a backfill, and a merge
-- would rewrite the revision snapshots the apply gate reads. The upgrade stops
-- here instead, naming each set, so the operator deletes all but one first.
do $$
declare
	duplicates text;
begin
	select string_agg(format('%s/%s:%s (%s)', repo_owner, repo_name, root_path, templates), '; ')
	into duplicates
	from (
		select repo_owner, repo_name, root_path,
			string_agg(id || ' on ' || source_ref, ', ' order by created_at, id) as templates
		from templates
		group by tenant_id, repo_owner, repo_name, root_path
		having count(*) > 1
	) shared;

	if duplicates is not null then
		raise exception 'templates share a repository and root path; delete all but one of each before upgrading (#747): %', duplicates;
	end if;
end $$;

drop index templates_identity_idx;
create unique index templates_identity_idx on templates (tenant_id, repo_owner, repo_name, root_path);
