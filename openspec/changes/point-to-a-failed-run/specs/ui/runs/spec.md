## ADDED Requirements

### Requirement: Point to a plan or an apply that failed

The page MUST point to the template's last run when that was a plan or an apply that failed.

#### Scenario: The last run failed

- **WHEN** the template's last run was a plan or an apply that failed
- **THEN** a notice says which of the two failed and when, and leads to its run

#### Scenario: Something ran since

- **WHEN** the template has run again since the failure
- **THEN** there is no notice about it
