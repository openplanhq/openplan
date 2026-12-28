## ADDED Requirements

### Requirement: Let you change an entry

The page MUST let you give an entry a new value without deleting it first.

#### Scenario: A new value for a secret

- **WHEN** you change a secret that is listed
- **THEN** you type its new value, hidden, without being shown the old one, and runs get the new one from then on

#### Scenario: A new value for a variable

- **WHEN** you change a variable that is listed
- **THEN** you start from the value it has, and runs get the new one from then on
