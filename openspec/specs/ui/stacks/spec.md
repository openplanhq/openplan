# Stacks

## Purpose

Take you to the stack you want: those that are running come first, then those that ran or changed last, and a search finds the rest. Say when any of them needs someone. The page is `/stacks`, open to anyone signed in.

## Requirements

### Requirement: List every stack you can see

The page MUST list every stack you can see, and no other, 20 at a time.

#### Scenario: Whose stacks

- **WHEN** the stacks are listed
- **THEN** only those you can see are there, and nothing says that others were left out

#### Scenario: More stacks than one page

- **WHEN** there are more stacks than are shown, and you choose Load more
- **THEN** the next ones, up to 20, appear under those already shown

#### Scenario: The last page

- **WHEN** every stack is shown
- **THEN** Load more isn't offered

#### Scenario: Few stacks you can see among many

- **WHEN** you can see only some of the stacks there are
- **THEN** each page still holds 20 that you can see, unless it is the last

#### Scenario: A stack that moves while you load more

- **WHEN** a stack moves up the order after you loaded a page, and you choose Load more
- **THEN** no stack is listed twice

#### Scenario: The next page fails

- **WHEN** Load more fails
- **THEN** the stacks already shown stay, and you can try again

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
- **THEN** its place, and what its row says, go by its last run, or by when it was created if it never ran

#### Scenario: What moves nothing

- **WHEN** someone saves the same variables again, adds or deletes an Environment entry, connects AWS or gives someone a role, a template on the stack syncs, or a template the stack no longer has is deleted from Templates
- **THEN** the stack keeps its place

### Requirement: Say what each stack is

Each row MUST say which stack it is, how many of its templates are applied, and what last happened on it.

#### Scenario: What a row says

- **WHEN** a stack is listed
- **THEN** its row says these and nothing else:
  - its name
  - its slug, when that isn't the one its name gives (a slug is a stack's short name, in small letters, digits and hyphens, which openplan makes from its name unless someone gives it another)
  - its tags, when it has any
  - how many of its templates are applied
  - whether it is running, or else whether it last ran or changed, and when

#### Scenario: How many are applied

- **WHEN** a stack is listed
- **THEN** the number counts the templates whose own page says applied, so one that has a run going, waits for approval, failed, has changed or was never applied isn't in it

#### Scenario: What the number means

- **WHEN** you point at the number, or a screen reader reads it
- **THEN** it says what is counted, such as "2 templates applied"

#### Scenario: A stack that ran last

- **WHEN** a stack isn't running, and it has run since it last changed
- **THEN** its row says how long ago a run on it last ended (discarding its plan ends it), or stopped to wait for approval, such as "Ran 3 minutes ago"

#### Scenario: A stack that changed last

- **WHEN** a stack isn't running, and it has changed since it last ran, or never ran
- **THEN** its row says how long ago it changed, such as "Changed 3 minutes ago"

#### Scenario: A run that is going

- **WHEN** a stack is running
- **THEN** its row says "Running now"

#### Scenario: A stack with nothing on it yet

- **WHEN** a stack has no run and no change yet
- **THEN** its row says "Never ran"

#### Scenario: A template that is gone

- **WHEN** the last thing on a stack was a run that destroyed one of its templates
- **THEN** its row says how long ago that run ended

### Requirement: Search every stack you can see

The search MUST look through every stack you can see, those not loaded yet included, by name, slug and tags.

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

#### Scenario: Where it matched

- **WHEN** a stack is found
- **THEN** the letters that matched are marked wherever its row shows them: in its name, its tags, and its slug when that is there

#### Scenario: More results than one page

- **WHEN** more than 20 stacks match
- **THEN** they come 20 at a time too, in the same order

#### Scenario: Still searching

- **WHEN** you change what you typed, and the new results aren't there yet
- **THEN** the last ones stay, and the page doesn't say that nothing matches

#### Scenario: No match

- **WHEN** you can see some stacks, and none of them matches
- **THEN** the page says so, rather than that there are no stacks

#### Scenario: Nothing to list while something is typed

- **WHEN** you can see no stack at all, and something is still in the search
- **THEN** the page says what it says when the search is empty

#### Scenario: A search that fails

- **WHEN** a search fails
- **THEN** the page says so and offers Retry, rather than that nothing matches

#### Scenario: Coming back to the list

- **WHEN** you open a stack from a search, and come back to the list without leaving Stacks or reloading in between
- **THEN** what you typed is still there, and so are its results

### Requirement: Lead to the stack

Choosing a stack MUST open its own page.

#### Scenario: Choosing a stack

- **WHEN** you choose a stack in the list
- **THEN** its page opens

### Requirement: Keep the list up to date

While you look, the page MUST keep up with runs and changes without a reload.

#### Scenario: A run ends

- **WHEN** a run ends, or stops to wait for approval, on a stack in the list, and no other run is going there
- **THEN** within about 30 seconds its row says when it ran, no longer "Running now", and how many templates are applied now

#### Scenario: A run starts

- **WHEN** a run starts, or a plan that waited is approved, on a stack you can see, and your search finds it if you typed one
- **THEN** within about 30 seconds the stack is among those that are running, at the top, and its row says "Running now"

#### Scenario: Someone changes a stack

- **WHEN** someone changes a stack you can see that isn't running, and your search finds it if you typed one
- **THEN** within about 30 seconds it comes right after those that are running, and its row says it changed

#### Scenario: The list can't be brought up to date

- **WHEN** bringing the list up to date fails
- **THEN** the stacks already shown stay

### Requirement: Say how much needs attention

The page MUST say how much needs attention across every stack you can see, and lead to it.

#### Scenario: How many stacks need attention

- **WHEN** anything on a stack you can see needs a person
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

#### Scenario: While you search

- **WHEN** you search
- **THEN** the line still counts every stack you can see, not only those found

#### Scenario: Attention can't be read

- **WHEN** what needs attention can't be loaded
- **THEN** the stacks are still listed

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

**A template isn't counted as applied while a run of it is going** (owner, 2027-01-01): the number goes down by one during a run, as it does while a plan waits. Counting it would keep the number still, but it would say applied where the template's own page says planning.

**The page lists stacks and nothing about their templates but how many are applied** (owner, 2026-12-30): a stack's templates are on its own page.

**A row doesn't say what needs a person** (owner, 2026-12-30): the line above the list says it, and leads to the page that lists it all.

**The stacks where something is happening come first, whether someone ran something or changed something** (owner, 2026-12-31): those are mostly the ones people are looking for. Buried far down they are hard to find, and the page doesn't feel alive. A plan that starts to wait isn't a third kind, since it has just run.

**20 stacks at a time** (owner, 2026-12-31): it was 50.

**Stacks that are running stay on top, however long they run** (owner, 2026-12-31), for the same reason.

**The box is called Search, not Filter** (owner, 2026-12-31): it looks through every stack you can see, not only those on the page.
