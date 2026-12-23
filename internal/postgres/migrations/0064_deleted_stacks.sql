-- A stack can be deleted (#990). Its row is marked, not removed: installs and
-- runs name it, and they are the history a delete keeps. deleted_at is what
-- every read of a stack leaves out, and every write under one checks.
alter table stacks
	add column deleted_at timestamptz,
	add column deleted_by text,
	add constraint stacks_deleted_by check ((deleted_at is null) = (deleted_by is null));

-- A slug is unique among the stacks there are, so a new one can take a deleted
-- one's. Every stack there is now was unique under the wider index already.
drop index stacks_tenant_id_slug_idx;
create unique index stacks_tenant_id_slug_idx on stacks (tenant_id, slug) where deleted_at is null;
