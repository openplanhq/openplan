## Why

The table of what each template signs in to AWS with shows only while the stack itself is connected. On a stack where some templates have a connection or roles of their own, you have to open each template to find out. Where an Environment has an AWS access key, not even that helps: the stack's page and the template's tab say only that it isn't connected, though its runs sign in with the key.

## What Changes

- A stack's page says what each of its templates signs in with, whether or not the stack is connected.
- A template's tab says when a key in an Environment signs its runs in.
