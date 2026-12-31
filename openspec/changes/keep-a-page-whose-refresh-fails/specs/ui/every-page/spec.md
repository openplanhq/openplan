## ADDED Requirements

### Requirement: Keep a page that can't be brought up to date

A page MUST keep what it shows when it can't be brought up to date.

#### Scenario: A refresh that fails

- **WHEN** Stacks, Needs attention, a run's page, or the page or the list of a template that is syncing is open, and bringing it up to date fails
- **THEN** what it showed stays, and the page says it may be out of date

#### Scenario: A page that never loaded

- **WHEN** a run's page or Needs attention couldn't be loaded, and openplan tries it again by itself
- **THEN** the page goes on saying so, with Retry, until it loads
