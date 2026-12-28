## Why

A template whose folder has no Terraform or OpenTofu files syncs as if it were fine, and that commit becomes its latest. Nothing looks wrong until a stack that adds it, or moves to it, fails to plan. A commit that moves the module's files is enough to cause it, and a branch's new commits sync by themselves. [#965](https://github.com/openplanhq/openplan/issues/965)

## What Changes

- A folder with no Terraform or OpenTofu files is refused, when it is registered and when it syncs.
