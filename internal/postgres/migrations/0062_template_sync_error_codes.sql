-- Why a sync was invalid, as a code a client words as a headline and a next
-- step (#455), when the cause is one a person commonly hits and can fix.
-- error_summary keeps the reason as the sync wrote it, which the client shows
-- as the details. '' is a sync with no code: one that did not fail, or failed
-- for any other reason. Syncs that ended before this column keep ''.
--
-- The codes are API contract (docs/openapi.yaml), so the column admits no
-- other. The list must stay equal to the domain.TemplateSyncErrorCode
-- constants.
alter table template_syncs
	add column error_code text not null default ''
	constraint template_syncs_error_code_check check (
		error_code in (
			'',
			'ref_not_found',
			'repo_not_found',
			'root_path_not_found',
			'module_invalid'
		)
	);
