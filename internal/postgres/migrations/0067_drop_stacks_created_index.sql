-- The list of stacks was read newest first (0034), a page at a time by this
-- index. It is in the order of stack_activity now, and every other read of
-- stacks takes the whole tenant's, or one by its id.
drop index stacks_tenant_id_created_at_id_idx;
