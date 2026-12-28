## MODIFIED Requirements

### Requirement: Say what state it is in

When you open the template, and once what needs attention has loaded, the page MUST say its state in a word or two. What needs a person MUST come first, then a destroy under way, then a plan or an apply that is going; otherwise the state says whether the template is still set to what was last applied. Applied doesn't mean that nobody has changed the cloud since: only a plan finds that out.

#### Scenario: A plan that waits

- **WHEN** a plan of the template waits for approval
- **THEN** the state is waiting for approval, whatever was applied before

#### Scenario: A failed destroy, about to be tried again

- **WHEN** the template's destroy stopped partway and the plan to destroy it again waits for approval
- **THEN** the state is waiting for approval

#### Scenario: A plan or an apply that failed

- **WHEN** the template's last run was a plan or an apply that failed
- **THEN** the state is plan failed or apply failed, whatever was applied before

#### Scenario: A destroy that stopped partway

- **WHEN** the template's destroy stopped partway, and no new one waits for approval or is under way
- **THEN** the state is destroy failed, whatever was applied before

#### Scenario: A destroy under way

- **WHEN** you open the template while what it made is being destroyed
- **THEN** the state is destroying, not applied

#### Scenario: Still set to what was applied

- **WHEN** the template was applied, no run of it since failed, found nothing to change, waits for approval or is going, and it is still set to the revision and the variables it was applied with
- **THEN** the state is applied

#### Scenario: A run that found nothing to change

- **WHEN** the template's last run was a plan or an apply that found nothing to change, and the revision and the variables are still those it ran
- **THEN** the state is applied

#### Scenario: Changed since the last apply

- **WHEN** the template was applied, no run of it since failed, found nothing to change, waits for approval or is going, and it is now set to another revision or to other variables
- **THEN** the state is changed

#### Scenario: Never applied

- **WHEN** no run of the template ever applied it, failed or found nothing to change, and none waits for approval or is going
- **THEN** the state is not applied

#### Scenario: The first apply is going

- **WHEN** a template that was never applied is being applied
- **THEN** the state says applying, rather than not applied
