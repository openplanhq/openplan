## ADDED Requirements

### Requirement: Keep every row up to date

The page MUST show what happens to every template of the stack without a reload, whichever template is open.

#### Scenario: An apply ends on another template

- **WHEN** an apply succeeds on a template that isn't open
- **THEN** its row says it was applied, without a reload
