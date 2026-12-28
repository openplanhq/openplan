## MODIFIED Requirements

### Requirement: Wait until someone says the roles are created

The page MUST NOT call a stack or a template connected, and no run may sign in with the connection, until someone says that AWS has created its roles, and openplan has signed in with both.

#### Scenario: Nobody has said so yet

- **WHEN** a connection was started, and nobody has said that the roles are created
- **THEN** the page it was started on says who is finishing it in AWS, and when it was started

#### Scenario: Runs in the meantime

- **WHEN** a run starts while its connection still waits
- **THEN** it doesn't sign in with that connection

#### Scenario: Saying they are created

- **WHEN** you choose "The roles are created", and openplan can sign in with both in the account you gave
- **THEN** the page shows it as connected, with its roles, and runs may sign in with them from then on

#### Scenario: A role that doesn't work

- **WHEN** you choose "The roles are created", and openplan can't sign in with one of them
- **THEN** the page says why in plain words, and runs go on signing in as they did before

#### Scenario: Someone else says so

- **WHEN** someone else says that the roles are created while you have the page open, and openplan can sign in with both
- **THEN** the page shows it as connected within about 5 seconds, without a reload

#### Scenario: Cancelling

- **WHEN** you cancel a connection that waits, whoever started it
- **THEN** it is gone at once, and nothing is asked first
