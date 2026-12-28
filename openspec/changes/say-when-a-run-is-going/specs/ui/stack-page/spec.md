## MODIFIED Requirements

### Requirement: Say where each template stands

When you open the stack, and once what needs attention has loaded, each row MUST say that its template is being planned or applied while it is, and otherwise whether it was applied, waits for approval or failed, and how long ago, unless it is being destroyed. It MUST mark a template that needs a person.

#### Scenario: A template that was applied

- **WHEN** a template was applied, and no run of it since failed, found nothing to change, waits for approval or is going
- **THEN** its row says Applied, with how long ago that was

#### Scenario: A run that found nothing to change

- **WHEN** a template's last run was a plan or an apply that found nothing to change
- **THEN** its row says Applied, with how long ago that run was

#### Scenario: A plan that waits

- **WHEN** a template's plan waits for approval
- **THEN** its row says how long ago it was planned, rather than when it was applied

#### Scenario: A plan, an apply or a destroy that failed

- **WHEN** a template's last run was a plan or an apply that failed, or its destroy stopped partway and no new one waits for approval or is under way
- **THEN** its row says how long ago it failed, rather than when it was applied

#### Scenario: A template nobody has applied

- **WHEN** no run of a template ever applied it, failed or found nothing to change, and none waits for approval or is going
- **THEN** its row says Never applied

#### Scenario: A template being destroyed

- **WHEN** you open the stack while what a template made is being destroyed
- **THEN** its row says neither that it was applied nor when

#### Scenario: A template that needs a person

- **WHEN** a template's plan waits, its last run was a plan or an apply that failed, or its destroy stopped partway and no new one is under way
- **THEN** its row is marked with which: plan to approve, plan failed, apply failed or destroy failed

#### Scenario: A failed destroy, about to be tried again

- **WHEN** a template's destroy stopped partway and the plan to destroy it again waits for approval
- **THEN** its row is marked destroy failed, and says that one more thing needs a person

#### Scenario: The first apply is going

- **WHEN** a template that was never applied is being applied
- **THEN** its row says applying, rather than Never applied
