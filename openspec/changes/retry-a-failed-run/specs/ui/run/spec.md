## ADDED Requirements

### Requirement: Offer the way on after a failure

The page of a plan or an apply that failed MUST let someone who may operate the stack start another run of the same kind, or say why they can't now.

#### Scenario: Trying again

- **WHEN** you may operate the stack, you open a plan or an apply that failed, and nothing stops a run of the template from starting
- **THEN** the page offers to run it again

#### Scenario: Something in the way

- **WHEN** you may operate the stack, you open a plan or an apply that failed, and something stops a run of the template from starting
- **THEN** the page says why it can't be run again

#### Scenario: A failed run you may only look at

- **WHEN** you can see the stack but not operate it, and you open a plan or an apply that failed
- **THEN** the page doesn't offer to run it again
