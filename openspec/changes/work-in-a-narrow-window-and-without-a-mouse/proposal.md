## Why

Every page should work in a window 1024 pixels wide, by keyboard alone and with a screen reader. Parts of that have tests, such as Skip to content, but nobody has gone through the pages that way. Two tables are known not to fit: [#793](https://github.com/openplanhq/openplan/issues/793) (Revisions table: fit a 1024 panel without scrolling) and [#794](https://github.com/openplanhq/openplan/issues/794) (Variables table: fit a 1024 panel; names, types and descriptions by the table rules).

## What Changes

- Each page is gone through at that width, by keyboard and with a screen reader, and what doesn't work is fixed.
