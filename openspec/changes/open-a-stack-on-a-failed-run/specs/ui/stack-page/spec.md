## ADDED Requirements

### Requirement: Open on what failed

With no plan to approve and no failed destroy, the page MUST open on a template whose last run was a plan or an apply that failed, before one that needs no one. A failed apply MUST come before a failed plan.

#### Scenario: A plan or an apply that failed

- **WHEN** you open the stack, no plan waits or is being applied, no destroy stopped partway, and a template's last run was a plan or an apply that failed
- **THEN** the page opens on that template, rather than on the first in the list

#### Scenario: Several that failed

- **WHEN** one template's last run was an apply that failed, and another's was a plan that failed
- **THEN** the page opens on the one whose apply failed
