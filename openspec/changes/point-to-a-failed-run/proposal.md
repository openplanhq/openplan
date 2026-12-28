## Why

When a template's last run was a plan or an apply that failed, the template's state says so above its tabs, but not when, and it leads nowhere. A plan that waits and a destroy that stopped partway each get a notice above the list of runs, which leads to the run. A failure you have to find in the list, though it needs a person just as much. [#577](https://github.com/openplanhq/openplan/issues/577)

## What Changes

- A template's Runs points to its last run when that was a plan or an apply that failed.
