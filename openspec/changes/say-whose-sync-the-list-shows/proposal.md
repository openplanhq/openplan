## Why

Registering another branch of a template syncs that branch into it, and the list of templates then shows that sync as the template's own: sync failed beside a template that is fine, or a time from today beside a commit from weeks ago. It stays so until the template itself syncs again. [#936](https://github.com/openplanhq/openplan/issues/936)

The template's own page names the other branch once its sync has ended, but not while it is going.

## What Changes

- The list of templates tells a sync of another branch or tag from the template's own.
- A template's page names another branch or tag while it syncs, too.
