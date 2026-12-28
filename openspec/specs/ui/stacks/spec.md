# Stacks

## Purpose

Show the stacks you can reach and which need someone, and take you to the right one. The page is `/stacks`, open to anyone signed in.

## Requirements

### Requirement: List every stack you can see

The page MUST list every stack you can see, newest first, a page at a time.

#### Scenario: Whose stacks

- **WHEN** the stacks are listed
- **THEN** only those you can see are there

#### Scenario: The order of the list

- **WHEN** the stacks are listed
- **THEN** the newest comes first

#### Scenario: More stacks than one page

- **WHEN** you choose Load more
- **THEN** the next stacks appear under those already shown

#### Scenario: The next page fails

- **WHEN** Load more fails
- **THEN** the stacks already shown stay, and you can try again

#### Scenario: How many templates a stack has

- **WHEN** a stack is listed
- **THEN** its row says how many templates it has

#### Scenario: A stack with a slug of its own

- **WHEN** a stack's slug isn't the one its name gives (a slug is a stack's short name, in small letters, digits and hyphens, which openplan makes from its name unless someone gives it another)
- **THEN** its row shows the slug beside the name

### Requirement: Make trouble hard to miss

The page MUST say how much needs attention across every stack, and lead to it. It MUST mark each stack that has trouble.

#### Scenario: How many stacks need attention

- **WHEN** anything on any stack needs a person
- **THEN** a line above the list says how many stacks need attention, and leads to Needs attention

#### Scenario: How much failed and how much waits

- **WHEN** some runs failed and some plans wait
- **THEN** the line says how many of each

#### Scenario: Something failed

- **WHEN** a template's last run was a plan or an apply that failed, or its destroy stopped partway
- **THEN** the line is marked as a failure

#### Scenario: Plans only wait

- **WHEN** plans wait and nothing has failed
- **THEN** the line is marked as waiting

#### Scenario: All is well

- **WHEN** nothing needs a person
- **THEN** there is no line

#### Scenario: One stack with trouble

- **WHEN** something on a stack needs a person
- **THEN** its row says what

#### Scenario: One stack with several troubles

- **WHEN** a stack has more than one kind of trouble
- **THEN** its row names the worst (a failed apply, then a failed destroy, a failed plan, a plan that waits), then says how many more things need someone

#### Scenario: Attention can't be read

- **WHEN** what needs attention can't be loaded
- **THEN** the stacks are still listed

### Requirement: Find one stack among many

The filter MUST search every stack you can see, not only those already loaded.

#### Scenario: Filter by name

- **WHEN** you type in the filter
- **THEN** the list holds only the stacks that match, those not loaded yet included

#### Scenario: No match

- **WHEN** no stack matches
- **THEN** the page says so, rather than that you have no stacks

### Requirement: Keep the selection in the address

The page MUST select the stack its address names, so a reload or a shared link shows the same one.

#### Scenario: No stack in the address

- **WHEN** the address names no stack
- **THEN** the first stack is selected

#### Scenario: A stack in the address

- **WHEN** the address names a stack in the list
- **THEN** that stack is selected

#### Scenario: Choosing a stack

- **WHEN** you choose a stack in the list
- **THEN** that stack is selected, and the address names it

#### Scenario: A stack the list hasn't loaded

- **WHEN** the address names a stack further down than what is loaded, and the filter is empty
- **THEN** that stack shows, and no row is selected

### Requirement: Show a stack at a glance

The page MUST show the selected stack's templates, each with where its code is and its status, without opening the stack.

#### Scenario: Where a template's code is

- **WHEN** a template is shown
- **THEN** its repository and folder are under its name, and link to that folder on GitHub at the branch or tag that the revision it is set to came from

#### Scenario: When it was applied

- **WHEN** a template's status is applied
- **THEN** the page says how long ago it was applied

#### Scenario: When it was planned or failed

- **WHEN** a template's plan waits, or its last plan or apply failed
- **THEN** the page says how long ago that was, rather than when it was applied

#### Scenario: A plan that waits

- **WHEN** a template's plan waits for approval
- **THEN** its status links to that run

#### Scenario: A run that failed

- **WHEN** a template's last run was a plan or an apply that failed
- **THEN** its status links to that run

#### Scenario: A status that needs nobody

- **WHEN** a template's status needs no one
- **THEN** it is plain text

### Requirement: Lead into the stack

The page MUST link to the selected stack's own page and to its Cloud credentials, and to its Environment and Access when you manage the stack's access.

#### Scenario: Open the stack

- **WHEN** a stack is selected
- **THEN** Open stack leads to its page

#### Scenario: Someone who manages the stack's access

- **WHEN** you manage the stack's access
- **THEN** Environment and Access are offered

#### Scenario: Someone who only views the stack

- **WHEN** you can see the stack but don't manage its access
- **THEN** Cloud credentials is offered, and Environment and Access are not

#### Scenario: Settings

- **WHEN** a stack is selected
- **THEN** its Settings is not offered here, only on its own page

### Requirement: Say what to do when there are no stacks

The page MUST say what to do next, or whom to ask, when there is nothing to list.

#### Scenario: Someone who may create stacks

- **WHEN** there are no stacks and you may create one
- **THEN** the page says what a stack is for, and offers Create stack

#### Scenario: A platform viewer

- **WHEN** there are no stacks and you may only view them
- **THEN** the page says stacks appear once someone creates one

#### Scenario: Someone with no role

- **WHEN** you have no role anywhere
- **THEN** the page says you have no access and whom to ask for it, rather than that there are no stacks

#### Scenario: Whoever runs the server

- **WHEN** you have no role anywhere, and open "I run the server openplan is on"
- **THEN** the page shows the line to run on the server that makes you an admin, for Docker Compose and for Kubernetes

#### Scenario: Someone given their first role

- **WHEN** the page says you have no access, someone gives you a role, and you leave Stacks and come back
- **THEN** it no longer says so, without a reload

#### Scenario: Someone who loses their last role

- **WHEN** you lose your last role while openplan is open, and then open Stacks
- **THEN** the page says you have no access, without a reload

## Why These Decisions

**A template's status is the link to its run, with no column of actions** (owner, 2026-12-03): buttons moved the columns as plans started to wait.
