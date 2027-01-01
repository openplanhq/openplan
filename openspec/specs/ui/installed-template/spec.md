# Installed template

## Purpose

Say what one template installed on a stack is and what state it is in, on every one of its tabs, because people decide to apply from it. It is at `/stacks/<id>/templates/<id>`, and on the stack's own page for the template that page opens on. It is open to anyone who can see the stack.

## Requirements

### Requirement: Say what is installed

The page MUST name the template, its state, and the branch or tag it is on, on every one of its tabs.

#### Scenario: On one of its tabs

- **WHEN** a template is open
- **THEN** its name, its state and the branch or tag that the revision it is set to came from are at the top

#### Scenario: On another of its tabs

- **WHEN** you go to another of its tabs
- **THEN** its name, its state and its branch or tag are still at the top

### Requirement: Say what state it is in

When you open the template, and once what needs attention has loaded, the page MUST say its state in a word or two. A run that hasn't finished MUST come first: what it is doing, in the word the list of runs has for it, or that its plan waits for approval. Then comes a failure; otherwise the state says whether the template is still set to what was last applied. Applied doesn't mean that nobody has changed the cloud since: only a plan finds that out.

#### Scenario: A run that is going

- **WHEN** the template is being planned or applied
- **THEN** the state is planning or applying, whatever was applied before

#### Scenario: The first apply is going

- **WHEN** a template that was never applied is being applied
- **THEN** the state is applying, rather than not applied

#### Scenario: A run that hasn't begun

- **WHEN** the template's run is queued, or its plan was approved and the apply hasn't begun
- **THEN** the state is queued, or approved

#### Scenario: A plan that waits

- **WHEN** a plan of the template waits for approval
- **THEN** the state is waiting for approval, whatever was applied before

#### Scenario: A failed destroy, about to be tried again

- **WHEN** the template's destroy stopped partway and the plan to destroy it again waits for approval
- **THEN** the state is waiting for approval

#### Scenario: A plan or an apply that failed

- **WHEN** the template's last run was a plan or an apply that failed
- **THEN** the state is plan failed or apply failed, whatever was applied before

#### Scenario: A destroy that stopped partway

- **WHEN** the template's destroy stopped partway, and no new one waits for approval or is under way
- **THEN** the state is destroy failed, whatever was applied before

#### Scenario: A destroy under way

- **WHEN** you open the template while what it made is being destroyed
- **THEN** the state is destroying, not applied, and not applying either, which is the list of runs' word for it

#### Scenario: Still set to what was applied

- **WHEN** the template was applied, no run of it since failed, found nothing to change, waits for approval or is going, and it is still set to the revision and the variables it was applied with
- **THEN** the state is applied

#### Scenario: A run that found nothing to change

- **WHEN** the template's last run was a plan or an apply that found nothing to change, and the revision and the variables are still those it ran
- **THEN** the state is applied

#### Scenario: Changed since the last apply

- **WHEN** the template was applied, no run of it since failed, found nothing to change, waits for approval or is going, and it is now set to another revision or to other variables
- **THEN** the state is changed

#### Scenario: Never applied

- **WHEN** no run of the template ever applied it, failed or found nothing to change, and none waits for approval or is going
- **THEN** the state is not applied

### Requirement: Keep the state up to date

While you look, the state MUST change without a reload as a run of the template starts, moves and ends.

#### Scenario: A run starts while you look

- **WHEN** a run of the template that is open starts
- **THEN** the state says what it is doing, without a reload

#### Scenario: A destroy begins while you look

- **WHEN** a destroy of the template that is open begins to remove what it made
- **THEN** the state says destroying, without a reload

#### Scenario: A plan starts to wait while you look

- **WHEN** a plan of the template that is open starts to wait for approval
- **THEN** the state says waiting for approval, without a reload

#### Scenario: An apply ends while you look

- **WHEN** an apply of the template that is open succeeds
- **THEN** the state says applied, without a reload

#### Scenario: A run fails while you look

- **WHEN** a run of the template that is open fails
- **THEN** the state says plan failed or apply failed, without a reload

### Requirement: Say when a newer revision is out

The page MUST say when the template's latest revision is another one than the one here and the template is different in it, if both came from the branch the template follows, or if openplan knows the branch of the one here to be merged into the latest's. When you may change the revision now, it MUST lead to where you do.

#### Scenario: A newer revision

- **WHEN** the template's latest revision is another one than the one here, both came from the branch the template follows, the template is different in the latest, and you may change the revision now
- **THEN** the page says update available, and leads to Change revision

#### Scenario: A newer revision with the same code

- **WHEN** the template's latest revision is another one than the one here, openplan kept what the template's code was in both, and it is the same, such as after a change was undone
- **THEN** the page says nothing of an update

#### Scenario: A revision from before openplan compared them

- **WHEN** the template's latest revision is another one than the one here, both came from the branch the template follows, and openplan read either of them before it kept what a template's code was
- **THEN** the page says update available

#### Scenario: From a branch that was merged since

- **WHEN** the revision here came from another branch than the one the template follows, openplan knows that branch to be merged into the one the latest revision came from, and the template is different in the latest
- **THEN** the page says update available

#### Scenario: From a branch that wasn't merged

- **WHEN** the revision here came from another branch than the one the template follows, and openplan doesn't know that branch to be merged into the one the latest revision came from
- **THEN** the page says nothing of an update

#### Scenario: Nothing newer to follow

- **WHEN** the template is set to its latest revision, whatever newer ones came from other branches
- **THEN** the page says nothing of an update

#### Scenario: When the revision can't be changed

- **WHEN** an update is out, and a run is going, a plan waits, a destroy is under way or stopped partway, or you may only look
- **THEN** the page still says update available, and it leads nowhere

#### Scenario: When openplan can't tell

- **WHEN** the template's revisions can't be loaded
- **THEN** the page says nothing of an update, and the rest of it still works

### Requirement: Lead to everything about the template

The page MUST lead to the template's Runs, Variables, Cloud credentials and Settings, and to its Environment when you manage the stack's access.

#### Scenario: Someone who only views the stack

- **WHEN** you can see the stack but don't manage its access
- **THEN** the tabs are Runs, Variables, Cloud credentials and Settings

#### Scenario: Someone who manages the stack's access

- **WHEN** you manage the stack's access
- **THEN** Environment is among the tabs too

#### Scenario: The tab that is open

- **WHEN** a tab is open
- **THEN** it is marked, Runs also while you read one run, and Settings also while you change the revision

### Requirement: Say when the template isn't there

The page MUST say when the template its address names isn't on the stack, and MUST NOT say so before looking again.

#### Scenario: A template added a moment ago

- **WHEN** the template was added after the page last read the stack
- **THEN** it shows, without a reload

#### Scenario: A template that isn't on the stack

- **WHEN** the template isn't on the stack when the page looks again
- **THEN** the page says that it isn't installed on this stack

#### Scenario: Looking again fails

- **WHEN** the stack can't be read again
- **THEN** the page says that it couldn't load the stack and offers Retry, rather than that the template isn't installed

### Requirement: Keep what you read when the template goes

The page MUST stay on a template whose destroy ends while its own address is open, so you can read the run to its end.

#### Scenario: Its destroy ends while you read the run

- **WHEN** you read a run at the template's own address and the template's destroy ends
- **THEN** the run stays, the state says destroyed, and the tabs are gone

## Why These Decisions

**What a run is doing is said in the word the list of runs has for it** (owner, 2027-01-01): so the state and the run under it agree. That is why queued and approved are states too, though they often last only a moment.

**The page says "update available" and not what the update is** (owner, 2026-12-22): Change revision, one click away, says which commit it is.

**A template from a branch that isn't merged says nothing of a newer revision** (owner, 2026-12-23): following the template's own branch would drop what only the other branch has. Change revision, where the choice is made, says so.

**An update means the template's code is different** (owner, 2027-01-01): what counts is the commit installed here against the latest one, not how many commits lie between them.
