## ADDED Requirements

### Requirement: Tell apart what waits for you

The page MUST tell apart the plans you may approve from those only others may.

#### Scenario: A plan you may not approve

- **WHEN** a plan waits on a stack where you can't approve it
- **THEN** its row says that it waits for someone else

#### Scenario: A plan you may approve

- **WHEN** a plan waits on a stack where you can approve it
- **THEN** its row says that it waits for you
