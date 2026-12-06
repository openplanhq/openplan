-- A stack's page lists its installs by stack (#827). The only index naming
-- stack_id was partial on active installs, which a "not destroyed" filter
-- can't use, so every stack page scanned every install, destroyed ones
-- included, and those are kept forever.
create index stack_templates_tenant_id_stack_id_idx on stack_templates (tenant_id, stack_id);
