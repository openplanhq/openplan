## Why

A key or a role in an Environment can win over a connection. When an Environment can't be loaded, Cloud credentials doesn't say so: it names the connection as what signs the runs in, or says that nothing is connected, though something in that Environment may sign them in instead.

## What Changes

- Cloud credentials says when it couldn't read an Environment, and doesn't guess what signs a template in.
