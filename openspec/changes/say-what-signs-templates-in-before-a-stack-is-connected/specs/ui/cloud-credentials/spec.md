## ADDED Requirements

### Requirement: Say what signs each template in without the stack's connection

While a stack isn't connected, its page MUST tell those who manage its access what each of its templates signs in to AWS with, and a template's tab what that template does.

#### Scenario: One template is connected on its own

- **WHEN** a stack isn't connected, and one of its templates has a connection of its own
- **THEN** the stack's page lists every template with what it signs in with, and says that this one signs in with its own connection

#### Scenario: A key in an Environment

- **WHEN** nothing is connected, and an AWS access key in an Environment signs a template in
- **THEN** the stack's page and the template's tab say so, rather than only that it isn't connected
