-- Nothing lists a tenant's revisions newest first any more (#298): labelling
-- installs reads only the revisions they want, by id, and a template's
-- revisions page has an index of its own (tenant_id, template_id, created_at,
-- id). This one only served the tenant-wide list.
drop index template_revisions_tenant_id_created_at_id_idx;
