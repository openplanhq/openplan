## ADDED Requirements

### Requirement: List a destroy that failed before it began

The page MUST list a destroy that failed before it destroyed anything.

#### Scenario: A destroy whose plan failed

- **WHEN** a template's last run was a destroy that failed while it was being planned
- **THEN** it is listed, and its row says that nothing was destroyed
