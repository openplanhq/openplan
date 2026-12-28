## ADDED Requirements

### Requirement: Say when the state isn't known

The page MUST say so when it can't find out whether a plan of the template waits or its last run failed.

#### Scenario: What needs attention can't be loaded

- **WHEN** the template was applied, and what needs attention can't be loaded
- **THEN** the page says that it couldn't find out the template's state, rather than applied
