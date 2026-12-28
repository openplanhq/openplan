## ADDED Requirements

### Requirement: Refuse a folder that holds no module

A folder with no Terraform or OpenTofu files MUST NOT be registered as a template.

#### Scenario: A folder with no Terraform or OpenTofu files

- **WHEN** you register a folder that is in the repository but has no Terraform or OpenTofu files
- **THEN** the page says so, and no template is registered
