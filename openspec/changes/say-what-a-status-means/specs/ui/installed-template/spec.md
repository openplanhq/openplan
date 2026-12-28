## ADDED Requirements

### Requirement: Say what the state means

The page MUST let you find out what the template's state means, and what to do about it.

#### Scenario: A template that says changed

- **WHEN** you ask what changed means
- **THEN** the page says that the revision or the variables were changed after the last apply, or after the last run that found nothing to change, and that a plan and an apply bring the change live

#### Scenario: A template that says applied

- **WHEN** you ask what applied means
- **THEN** the page says that the revision and the variables the template is set to now were applied, or that a run with them found nothing to change, and that only a plan can tell whether someone has changed the cloud since
