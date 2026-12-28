## Why

openplan calls a stack connected as soon as someone says that the roles are created. It doesn't check, and the page doesn't say so, so a role that is missing or in another account shows only when a plan fails to sign in. [#842](https://github.com/openplanhq/openplan/issues/842)

## What Changes

- openplan signs in with both roles before it calls a stack or a template connected.
