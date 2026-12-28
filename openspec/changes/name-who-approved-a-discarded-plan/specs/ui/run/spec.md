## MODIFIED Requirements

### Requirement: Say who started it, approved it and discarded it

The page MUST name who started the run, who approved its plan, whether or not its apply has begun, and who discarded its plan, and say when each did.

#### Scenario: Who started it

- **WHEN** a run is open
- **THEN** the page names who started it, and when

#### Scenario: Who approved it

- **WHEN** a run's plan was approved, whether or not its apply has begun
- **THEN** the page names who approved it, and when they did, not when the apply began

#### Scenario: Approved, then discarded

- **WHEN** a run's plan was approved and then discarded before its apply began
- **THEN** the page names who approved it and who discarded it, each with when

#### Scenario: A run with Auto apply

- **WHEN** a run was started with Auto apply
- **THEN** the page names whoever started it as its approver, at the time they started it, and says that it was auto-approved

#### Scenario: Who discarded it

- **WHEN** a run's plan was discarded
- **THEN** the page names who discarded it, and when
