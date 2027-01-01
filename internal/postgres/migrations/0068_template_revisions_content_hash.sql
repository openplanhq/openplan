-- A hash of everything the template is made of at the commit, read at sync, so
-- two revisions can be told to be the same template (#1043). Revisions synced
-- before this keep '', which is never the same as any other: no backfill.
alter table template_revisions add column content_hash text not null default '';
