## ADDED Requirements

### Requirement: See and take away all of one person's roles

The system MUST let an admin see every role one person has, and take them all away at once unless that person is the only admin or a stack's only owner.

#### Scenario: Someone with roles in several places

- **WHEN** an admin looks up someone who has roles on the platform and on stacks
- **THEN** they see every one of them

#### Scenario: Taking them all away

- **WHEN** an admin takes away, at once, all the roles of someone who is neither the only admin nor a stack's only owner
- **THEN** that person has no role left, on the platform or on any stack
