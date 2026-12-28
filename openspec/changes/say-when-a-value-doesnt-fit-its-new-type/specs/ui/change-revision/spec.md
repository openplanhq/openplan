## ADDED Requirements

### Requirement: Say when a value doesn't fit its new type

The page MUST say so when the value of a variable doesn't fit its type in the revision picked, and MUST NOT put another value in its box.

#### Scenario: A map or a list that becomes text

- **WHEN** the template has a value for a variable that is a map or a list now and text in the revision picked
- **THEN** the page says that its type changed and that the value won't carry over, and its box is empty
