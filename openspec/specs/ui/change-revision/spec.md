# Change revision

## Purpose

Move an installed template to another revision, saying first what that does to its values. The page is `/stacks/<id>/templates/<id>/change-revision`, reached from the template's Settings and from "update available" at the top of the template's page, and open to anyone who may operate the stack. How the box of a variable works, and which values are refused, is in the spec for Variables.

## Requirements

### Requirement: Offer the revisions it can move to

The page MUST offer every other revision of the template, say which is which, and propose the latest when the template isn't on it.

#### Scenario: What you can choose from

- **WHEN** you open the list of revisions
- **THEN** every revision of the template is there, whatever its branch, newest first by when it was first synced

#### Scenario: Telling the revisions apart

- **WHEN** you open the list of revisions
- **THEN** each has its commit's subject line if there is one, the branch or tag it came from, its commit, and when it was first synced

#### Scenario: Which is the latest

- **WHEN** another branch has a newer revision than the template's latest
- **THEN** the template's latest is marked latest in the list, and the newer one isn't

#### Scenario: The revision it is on

- **WHEN** you open the list of revisions
- **THEN** the one the template is set to is marked current, and can't be picked

#### Scenario: Not on the latest

- **WHEN** Change revision has loaded, the template isn't being destroyed or left half destroyed, and its latest revision isn't the one it is on
- **THEN** the latest is picked for you, even when another branch has a newer one

#### Scenario: Already on the latest

- **WHEN** Change revision has loaded, the template isn't being destroyed or left half destroyed, and it is on its latest revision, with others to move to
- **THEN** none is picked for you, and nothing can be changed until you pick one

#### Scenario: Nothing to move to

- **WHEN** Change revision has loaded, the template isn't being destroyed or left half destroyed, and it has no other revision
- **THEN** the page says that there is none, in place of the list

### Requirement: Say what the move does

The page MUST name each variable that is new or dropped in the revision picked, and each whose value won't carry over because it is now sensitive. When you move to the latest, it MUST warn if openplan knows that the branch the latest came from doesn't have the commit the template is on.

#### Scenario: A new variable

- **WHEN** the revision picked takes a variable that the current one doesn't
- **THEN** the page says that it is new, and lists it before the others

#### Scenario: A variable that is dropped

- **WHEN** the current revision takes a variable that the one picked doesn't
- **THEN** the page says that it is no longer used and will be dropped

#### Scenario: A variable that is now sensitive

- **WHEN** a variable the template has a value for is sensitive in the revision picked
- **THEN** the page says that the value won't carry over, and names the secret to set instead

#### Scenario: Leaving a branch that isn't merged

- **WHEN** the latest is picked, and openplan knows that the branch the latest came from doesn't have the commit the template is on
- **THEN** the page warns first that changes made on the branch the template is on may be dropped, and names both branches

#### Scenario: Leaving a branch that is merged

- **WHEN** the latest is picked, and openplan knows that the branch the latest came from has the commit the template is on, or can't tell
- **THEN** there is no such warning

#### Scenario: Leaving a branch merged by squash or rebase

- **WHEN** the latest is picked, the branch the template is on was merged by squash or rebase into the one the latest came from, and openplan knows that the latter doesn't have the commit the template is on
- **THEN** the page warns all the same, since a squash or a rebase makes new commits of the old ones

#### Scenario: The two can't be compared

- **WHEN** the revisions, or the variables of the current one or of the one picked, fail to load because of a fault, while openplan is otherwise up
- **THEN** the page says that loading failed and offers Retry, rather than call variables new or dropped

### Requirement: Carry the values over

The page MUST start from the values the template has now, for each variable that keeps its type and isn't sensitive in the revision picked.

#### Scenario: A value both revisions take

- **WHEN** the template has a value for a variable that the revision picked takes too, with the same type, and it isn't sensitive there
- **THEN** its box holds that value, and it is kept if you change nothing

### Requirement: Let you leave without changing it

The page MUST let you go back to the template's Settings without changing anything.

#### Scenario: Choosing Cancel

- **WHEN** you choose Cancel before you change the revision
- **THEN** you are on the template's Settings, and the template stays on its revision

### Requirement: Change nothing in the cloud

Changing the revision MUST start no run, and MUST leave you where the next one is started.

#### Scenario: Once it is changed

- **WHEN** you stay on the page until the revision is changed
- **THEN** you are on the template's Runs, and no run was started

### Requirement: Say why it can't be moved

When the template can't be moved, it MUST stay on its revision, and the page MUST say why.

#### Scenario: A destroy is under way

- **WHEN** what the template made is being destroyed
- **THEN** the page says so in place of the form

#### Scenario: A destroy that stopped partway

- **WHEN** the template's destroy stopped partway
- **THEN** the page says that a template whose destroy failed can't change revision, in place of the form

#### Scenario: A run in the way

- **WHEN** you press Change revision while a run of the template is going, or its plan waits for approval
- **THEN** the template stays on its revision, and the page says which run is in the way and what to do about it

## Why These Decisions

**Leaving a branch that isn't merged gets one line here, and nothing at the top of the template's page** (owner, 2026-12-23): this is where the choice is made.

**Another branch's revision is never picked for you** (owner, 2026-11-30): the reason is in the spec for Add template.
