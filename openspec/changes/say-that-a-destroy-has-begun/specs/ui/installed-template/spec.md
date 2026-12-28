## ADDED Requirements

### Requirement: Say that a destroy has begun

The state MUST say that the template is being destroyed as soon as it is, without a reload.

#### Scenario: A destroy begins while you look

- **WHEN** a destroy of the template that is open begins to remove what it made
- **THEN** the state says destroying, without a reload
