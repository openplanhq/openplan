# Stacks

## Purpose

Show the stacks you can reach and which need someone, and take you to the right one. The page is `/stacks`, open to anyone signed in.

## Requirements

### Requirement: List every stack you can see

The page MUST list every stack you can see, a page at a time.

#### Scenario: Whose stacks

- **WHEN** the stacks are listed
- **THEN** only those you can see are there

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

### Requirement: Put what is running first, then the latest activity

The page MUST list the stacks that are running first, then the others by their latest activity, the latest first. A stack's activity is a run of one of its templates, a destroy included, or a change to one: it was added, or given other variables or another revision. A stack is running while a run on it has started, hasn't ended, and isn't waiting for approval.

#### Scenario: Stacks that are running

- **WHEN** a stack is running
- **THEN** it comes before every stack that isn't, however long ago its run started

#### Scenario: Several that are running

- **WHEN** more than one stack is running
- **THEN** the one where something happened last comes first, such as a run that started, was approved or began to apply

#### Scenario: Stacks that aren't running

- **WHEN** neither of two stacks is running
- **THEN** the one that ran or changed last comes first, whichever of the two it did

#### Scenario: A stack whose plan waits

- **WHEN** a run on a stack that isn't running stopped to wait for approval, and nothing has happened there since
- **THEN** the stack's place is by when the plan was ready, and nobody has to approve it for that

#### Scenario: What counts as a change

- **WHEN** someone adds a template to a stack that isn't running, or changes a template's variables or its revision there
- **THEN** the stack comes right after those that are running

#### Scenario: A stack where nothing has happened

- **WHEN** a stack has no run and no change yet
- **THEN** its place is by when it was created, so one you just created comes right after those that are running

#### Scenario: A stack from an older version

- **WHEN** a stack was changed before openplan kept track of changes, and nothing has happened there since
- **THEN** it goes by its last run, or by when it was created if it never ran

#### Scenario: What moves nothing

- **WHEN** someone saves the same variables again, adds or deletes an Environment entry, connects AWS or gives someone a role, a template on the stack syncs, or a template the stack no longer has is deleted from Templates
- **THEN** the stack keeps its place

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

The filter MUST look through every stack you can see, those not loaded yet included, by name, slug and tags.

#### Scenario: A stack that isn't loaded yet

- **WHEN** you search for a stack further down than what is loaded
- **THEN** it is found

#### Scenario: Several words

- **WHEN** you type several words
- **THEN** the list holds only the stacks that have every one of them, in any order, each anywhere in the name, the slug or a tag, such as "plat prod" for a stack tagged "env: production" and "team: platform"

#### Scenario: Part of a word, in capitals or not

- **WHEN** you type part of a word, in capitals or not
- **THEN** the stacks that have it are found

#### Scenario: A tag

- **WHEN** you type a tag as it is shown, such as "env: production", or without its space
- **THEN** the stacks with that tag are found; with the space it is two words, so others that have both are found too

#### Scenario: A slug that isn't shown

- **WHEN** you type a stack's slug, and its row leaves the slug out because the name gives it
- **THEN** the stack is found

#### Scenario: A stack you can't see

- **WHEN** a stack you can't see has what you typed
- **THEN** it isn't listed, and nothing says that anything was left out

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

**The stacks where something is happening come first, whether someone ran something or changed something** (owner, 2026-12-31): those are mostly the ones people are looking for. Buried far down they are hard to find, and the page doesn't feel alive. A plan that starts to wait isn't a third kind, since it has just run.

**Stacks that are running stay on top, however long they run** (owner, 2026-12-31), for the same reason.
