## MODIFIED Requirements

### Requirement: List who was given a role here

A stack's page MUST list everyone given a role on that stack, and the platform's everyone given a role on the platform, each with that role.

#### Scenario: On a stack

- **WHEN** you open a stack's Access
- **THEN** it lists those given a role on that stack, each with their role

#### Scenario: On the platform

- **WHEN** you open the platform's Access
- **THEN** it lists those given a role on the platform, each with their role

#### Scenario: The order of the list

- **WHEN** the people are listed
- **THEN** they are in order of role, highest first, then of name: owner, approver, operator, viewer on a stack, and admin, editor, viewer on the platform

#### Scenario: Someone whose role you just changed

- **WHEN** you change someone's role
- **THEN** they keep their place in the list until you come back to the page

#### Scenario: More than ten people

- **WHEN** more than ten people are listed
- **THEN** there is a filter, which leaves only those whose name or email contains what you type

#### Scenario: Nobody the filter matches

- **WHEN** nobody listed matches the filter
- **THEN** the page says so

#### Scenario: A stack nobody has a role on

- **WHEN** nobody was given a role on the stack
- **THEN** the page lists those who get in through the platform, rather than say that no one has access to it yet

## ADDED Requirements

### Requirement: Show who gets in through the platform

A stack's Access MUST show everyone who can get into the stack through a role on the platform.

#### Scenario: Someone with a role on the platform

- **WHEN** someone has a role on the platform, whether or not they have one on this stack
- **THEN** the stack's Access shows their role on the platform too, and says that it comes from there

#### Scenario: Changing a role that comes from the platform

- **WHEN** someone gets into the stack through a role on the platform
- **THEN** that role can't be changed on the stack's page, which says that it is changed on the platform's
