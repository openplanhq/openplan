## ADDED Requirements

### Requirement: Say when no template has synced yet

The page MUST NOT say that no template is registered when one is.

#### Scenario: Registered, but never synced

- **WHEN** templates are registered, and no sync of any has succeeded yet
- **THEN** the page says that they have no revision to add yet, and leads to Templates, where each one says how its sync goes
