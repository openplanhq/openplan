## ADDED Requirements

### Requirement: Say which stacks have it

The page MUST say which stacks have the template installed, before you change or delete it.

#### Scenario: Stacks that have it

- **WHEN** stacks you can see have the template installed, and it isn't destroyed there
- **THEN** the page names them

#### Scenario: Delete while a stack has it

- **WHEN** you may delete the template, and a stack still has it installed
- **THEN** the page says that it can't be deleted until it is destroyed there, without your pressing Delete
