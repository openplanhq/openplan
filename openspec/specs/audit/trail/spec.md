# The audit trail

## Purpose

What openplan writes down about who gave or took away a role, created or deleted a stack, decided on a plan, or was refused a change. Whoever runs the server reads it with a database query; `docs/operations.md` has one to start from.

## Requirements

### Requirement: Record role changes

The system MUST record in the audit trail each time someone gives, changes or takes away a person's role, and each time someone is made an admin from the server. Roles that go with a deleted stack are covered by that stack's one entry.

#### Scenario: On a stack

- **WHEN** someone gives a person a role on a stack, changes it or takes it away
- **THEN** the trail says who did it, whose role it is, on which stack, and what the role was before and after

#### Scenario: On the platform

- **WHEN** someone gives a person a role on the platform, changes it or takes it away
- **THEN** the trail says who did it, whose role it is, and what the role was before and after

#### Scenario: From the server

- **WHEN** the `make-admin` command, or the setting that names the first admins, makes someone an admin
- **THEN** the trail says who became an admin, who lost the role if the command was run with `--only`, and whether the command or the setting did it

### Requirement: Record who creates or deletes a stack

The system MUST record in the audit trail who creates a stack and who deletes one.

#### Scenario: A new stack

- **WHEN** someone creates a stack
- **THEN** the trail says who created it and is its owner

#### Scenario: A deleted stack

- **WHEN** someone deletes a stack
- **THEN** the trail says who deleted it, in one entry: the roles that go with the stack have none of their own

### Requirement: Record who decides on a plan

The system MUST record in the audit trail who approves a plan, who starts an apply that skips the approval, and who discards a plan.

#### Scenario: An approval

- **WHEN** someone approves a plan
- **THEN** the trail says who approved it, on which stack, and for which run

#### Scenario: An apply that skips the approval

- **WHEN** someone starts an apply that skips the approval
- **THEN** the trail names them as the one who approved it

#### Scenario: A discarded plan

- **WHEN** someone discards a plan
- **THEN** the trail says who discarded it, on which stack, and for which run

#### Scenario: A plan approved and then discarded

- **WHEN** one person approves a plan, and another discards it before its apply starts
- **THEN** the trail says who did each

### Requirement: Record who is refused a change

The system MUST record in the audit trail each change it refuses because of the person's role, because it would leave a stack without an owner or the platform without an admin, or because the plan to approve no longer holds.

#### Scenario: A role that doesn't allow it

- **WHEN** someone who is signed in is refused a change because their role doesn't allow it
- **THEN** the trail says who asked, for which kind of change, and that it wasn't permitted

#### Scenario: A stack they can't see

- **WHEN** someone who is signed in is refused a change to a stack, or to a template or a run on it, because they can't see that stack, and is told that it doesn't exist
- **THEN** the trail says who asked, for which kind of change, and on which stack

#### Scenario: The only owner or the only admin

- **WHEN** someone who manages access is refused because they would lower or take away the role of a stack's only owner, or of the only admin
- **THEN** the trail says who asked, whose role it is, and why it was refused

#### Scenario: An approval that comes too late

- **WHEN** someone who may approve a plan is refused because it no longer waits, or no longer matches the template's variables or revision
- **THEN** the trail says who asked, for which run, and why it was refused

### Requirement: Save a change with its entry

A change that the trail records MUST be saved together with its entry, or not at all.

#### Scenario: The entry can't be saved

- **WHEN** a role is given, changed or taken away, a stack is created or deleted, or a plan is approved or discarded, and the entry for it can't be saved
- **THEN** the change isn't made

#### Scenario: The change can't be made

- **WHEN** one of those changes fails
- **THEN** the trail doesn't say that it was made

### Requirement: Refuse with or without an entry

A refusal MUST stand when its entry can't be saved.

#### Scenario: A refusal that can't be recorded

- **WHEN** someone is refused a change because their role doesn't allow it, and the entry for it can't be saved
- **THEN** they are refused all the same, and the server's log says who asked and that the entry is missing

### Requirement: Say when, and in which request

An entry MUST say when it was made and, if a request led to it, which one.

#### Scenario: An entry from a request

- **WHEN** a request makes a change that the trail records, or is refused one
- **THEN** the entry has the time, and the ID that openplan gave the request and put in its answer

## Why These Decisions

**Discarding a plan is recorded, as approving one is** (owner, 2026-12-23): someone reading the trail saw the approval, but never the discard that undid it.
