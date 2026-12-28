## ADDED Requirements

### Requirement: Retry a run's logs

The page MUST offer to try again when the list of the run's logs, or what one command printed, can't be loaded.

#### Scenario: Trying the logs again

- **WHEN** the list of the run's logs can't be loaded
- **THEN** the page offers Retry, which loads it again

#### Scenario: Trying one log again

- **WHEN** what one command printed can't be loaded
- **THEN** its row offers Retry, which loads it again
