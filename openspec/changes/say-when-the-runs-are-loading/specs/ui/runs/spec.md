## ADDED Requirements

### Requirement: Say that the runs are loading

The page MUST say that the template's runs are loading, even to someone who can't start one.

#### Scenario: The runs load for someone who may only look

- **WHEN** you can see the stack but not operate it, and the template's runs haven't loaded yet
- **THEN** the page says that they are loading

#### Scenario: The runs load while a destroy is in the way

- **WHEN** the template is being destroyed, or its destroy stopped partway, and its runs haven't loaded yet
- **THEN** the page says that they are loading
