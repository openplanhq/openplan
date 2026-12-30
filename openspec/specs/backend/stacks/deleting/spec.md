# Deleting a stack

## Purpose

When a stack can be deleted, what goes with it and what stays. Who may delete one is in `backend/auth/roles`. That a stack keeps its name is here too.

## Requirements

### Requirement: Refuse while something is in the way

The system MUST refuse to delete a stack while a template on it is in the way. A template is in the way when it has an unfinished run, or when it was applied and no destroy of it has succeeded since.

#### Scenario: A template that was applied

- **WHEN** someone deletes a stack, a run of one of its templates began to apply its plan, or made a plan with no changes, and no destroy of that template has succeeded since
- **THEN** it is refused, and the stack and everything on it stay as they were

#### Scenario: An apply with no record of how far it got

- **WHEN** an apply of a template has ended, openplan has no record of how far it got, and no destroy of the template has succeeded since
- **THEN** the template counts as one that was applied

#### Scenario: An unfinished run

- **WHEN** someone deletes a stack, and one of its templates has a run that is queued or going, or a plan that waits to be approved or applied
- **THEN** it is refused

#### Scenario: What is in the way

- **WHEN** a delete is refused because of what is on the stack
- **THEN** the answer names every template in the way, and says what to do about each

### Requirement: Delete once nothing is in the way

The system MUST delete a stack, when someone who may asks for it, once none of its templates is in the way.

#### Scenario: A template that was destroyed

- **WHEN** a template on the stack was applied, a destroy of it has succeeded since, and it has no unfinished run
- **THEN** it isn't in the way

#### Scenario: A destroy with nothing to remove

- **WHEN** a template was applied, and the plan of a destroy since found nothing to remove
- **THEN** it counts as destroyed, and isn't in the way

#### Scenario: A template that was never applied

- **WHEN** a template was never run, or every run of it is over and openplan's record of them shows that none began to apply its plan or made a plan with no changes
- **THEN** it isn't in the way, and needs no destroy first

### Requirement: Delete all of it or nothing

Deleting a stack MUST happen as a whole or not at all, whatever else changes on it at that moment.

#### Scenario: A part that can't be saved

- **WHEN** part of a delete can't be saved, such as its entry in the audit trail
- **THEN** the stack stays, with its secrets and everyone's roles on it

#### Scenario: A change at the same moment

- **WHEN** someone starts a run on a stack, or adds a template, a secret or a role to it, just as someone else deletes it
- **THEN** either the change isn't made, because there is no such stack any more, or it is made first: a run then stops the delete, and anything else goes with the stack

### Requirement: Leave nobody a way in

A deleted stack MUST be to everyone, admins included, as if it didn't exist.

#### Scenario: The stack and its runs

- **WHEN** someone who had a role on a deleted stack, or an admin, asks for it, or for a run of a template that was on it
- **THEN** they get the answer they would get if it didn't exist

#### Scenario: The list of stacks

- **WHEN** someone lists the stacks, or searches them
- **THEN** a deleted one isn't there

#### Scenario: Its roles

- **WHEN** a stack has been deleted
- **THEN** nobody has a role on it any more

### Requirement: Erase its secrets

Deleting a stack MUST erase every secret and variable in its own Environment and in the Environment of each template on it, and the AWS connections of all of them.

#### Scenario: Secrets and AWS connections

- **WHEN** a stack is deleted
- **THEN** everything in its own Environment and in the Environment of each template on it is erased, and so is every AWS connection of the stack and of its templates

#### Scenario: Another stack's

- **WHEN** a stack is deleted
- **THEN** another stack's templates and their secrets stay as they were

### Requirement: Keep its history

Deleting a stack MUST keep its runs, their logs and what the audit trail says about it.

#### Scenario: Its runs and their logs

- **WHEN** a stack has been deleted
- **THEN** the runs of its templates, and the logs of those runs, are still stored, though nobody can open them in openplan

#### Scenario: Its part of the audit trail

- **WHEN** a stack has been deleted
- **THEN** the audit trail still has every entry about it, and says who deleted it

### Requirement: Free its name

The system MUST let a new stack take the name of a deleted one, and give it nothing of the old one's.

#### Scenario: A new stack with the same name

- **WHEN** someone creates a stack with the name of a deleted one
- **THEN** it is created, and gets none of the old one's templates, secrets or roles

### Requirement: Keep the name it was created with

A stack MUST keep the name it was created with.

#### Scenario: Another name

- **WHEN** someone tries to give a stack another name, even as an admin
- **THEN** it is refused, and the stack keeps the name it has

## Why These Decisions

**A stack can't be deleted while something is in the way** (owner, 2026-12-23): the aim is that whoever deletes one needn't wonder whether something of it still runs in the cloud.

**A stack can't be renamed, for now** (owner, 2026-12-23).
