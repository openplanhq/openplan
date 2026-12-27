-- Whether a revision's commit is in the history of its template's latest
-- commit, so a stack installed from a branch that was since merged can be told
-- about newer revisions (#978). A sync answers it for revisions first synced
-- from another ref than the template's. Null is not known: not answered since
-- latest last moved, or the template's own ref, which needs no answer.
alter table template_revisions
	add column in_latest_history boolean;
