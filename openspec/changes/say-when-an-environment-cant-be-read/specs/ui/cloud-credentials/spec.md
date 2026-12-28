## ADDED Requirements

### Requirement: Say when an Environment can't be read

The page MUST tell those who manage the stack's access when it couldn't read an Environment, rather than guess what signs a template in.

#### Scenario: On a connected stack

- **WHEN** a stack is connected, and its Environment or its templates' can't be loaded
- **THEN** its page still shows the connection, says which it couldn't read, and says of each template that depends on it that it can't tell what signs it in

#### Scenario: With nothing connected

- **WHEN** nothing is connected, and an Environment that could sign the runs in can't be loaded
- **THEN** the page says that it couldn't read it, as well as that nothing is connected
