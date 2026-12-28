## ADDED Requirements

### Requirement: Read the trail in openplan

The system MUST let a platform admin read the audit trail in openplan, and nobody else.

#### Scenario: An admin

- **WHEN** a platform admin opens the audit trail
- **THEN** they see its entries, and can narrow them down to a stack, a person or a kind of change

#### Scenario: Someone who isn't an admin

- **WHEN** someone who isn't a platform admin asks for the audit trail
- **THEN** they are told that it isn't permitted
