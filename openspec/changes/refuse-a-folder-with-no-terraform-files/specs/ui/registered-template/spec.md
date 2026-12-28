## ADDED Requirements

### Requirement: Say when the module's files are gone

A template whose folder has no Terraform or OpenTofu files MUST NOT read as in step with its repository.

#### Scenario: A commit that moved the files away

- **WHEN** the branch the template follows has a new commit that leaves the template's folder with no Terraform or OpenTofu files, and the template syncs
- **THEN** the page says that the sync failed because the folder has no Terraform or OpenTofu files, and the template stays on the commit it was on
