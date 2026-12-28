## ADDED Requirements

### Requirement: Tell another branch's sync from the template's own

The page MUST NOT let a sync of another branch or tag read as the sync of the one the template follows.

#### Scenario: Another branch or tag that is going, failed or stalled

- **WHEN** the last sync was of another branch or tag, registered into the template, and it is still going, failed or stalled
- **THEN** the template's row doesn't say that the template itself is syncing, or that its own sync failed or stalled

#### Scenario: Another branch or tag that synced

- **WHEN** the last sync was of another branch or tag, registered into the template, and it succeeded
- **THEN** the template's row doesn't give that time as when the template itself last synced
