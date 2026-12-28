## MODIFIED Requirements

### Requirement: Let the right people decide

The page MUST offer a plan that waits to those who may approve it, and let them approve exactly that plan. Whoever may operate the stack MUST be able to discard it until its apply begins.

#### Scenario: Someone who may approve

- **WHEN** a plan that isn't a destroy's waits, and you may approve it
- **THEN** Approve and Discard are offered

#### Scenario: Someone who may only operate

- **WHEN** a plan waits, and you may operate the stack but not approve its plans
- **THEN** Discard is offered, and neither Approve nor, on a destroy, Destroy is

#### Scenario: Someone who may only look

- **WHEN** a plan waits, and you can see the stack but not operate it
- **THEN** you are offered no way to approve or discard it

#### Scenario: Approving a plan

- **WHEN** you approve a plan
- **THEN** what is applied is exactly that plan, not a new one

#### Scenario: Discarding a plan

- **WHEN** you discard a plan
- **THEN** the run is discarded, and nothing is applied

#### Scenario: A decision that is refused

- **WHEN** openplan refuses your decision, as when someone else decided first
- **THEN** the page says why

#### Scenario: A plan that was approved

- **WHEN** a plan was approved and its apply hasn't begun, and you may operate the stack
- **THEN** Discard is offered, and neither Approve nor, on a destroy, Destroy is

#### Scenario: Nothing to decide

- **WHEN** the run has no plan that waits for approval, or for its apply to begin
- **THEN** neither Approve nor Discard is offered
