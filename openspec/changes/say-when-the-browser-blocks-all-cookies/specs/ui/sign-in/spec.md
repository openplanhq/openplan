## ADDED Requirements

### Requirement: Say when the browser blocks all cookies

openplan MUST say that blocked cookies are why signing in fails.

#### Scenario: A browser that blocks everything openplan stores

- **WHEN** you come back from the identity provider, and your browser kept nothing openplan stored
- **THEN** the page says that cookies are blocked, and what to do about it
