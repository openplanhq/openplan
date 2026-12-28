## ADDED Requirements

### Requirement: Skip a deleted stack on the way back

Going back after deleting a stack MUST NOT open a page of that stack.

#### Scenario: Back past the stack's own page

- **WHEN** you open a stack, then its Settings, delete it, and go back in the browser
- **THEN** you are on the page you opened the stack from
