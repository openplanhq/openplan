## Why

A destroy that fails while it is still being planned isn't on Needs attention, and the template's status reads as if nobody had asked for it. Only the template's own runs show that it failed, so nobody who looks elsewhere learns that it didn't happen. [#529](https://github.com/openplanhq/openplan/issues/529) (A destroy that fails before it starts destroying isn't flagged anywhere)

## What Changes

- Needs attention lists a destroy that failed before it destroyed anything.
