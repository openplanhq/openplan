## ADDED Requirements

### Requirement: Say which branch is syncing

While another branch or tag syncs into the template, the page MUST NOT let that read as a sync of the one the template follows.

#### Scenario: Another branch or tag that is going

- **WHEN** another branch or tag, registered into this template, is syncing
- **THEN** the page names that branch or tag, so the sync doesn't read as the template's own
