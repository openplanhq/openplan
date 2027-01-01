# Registered template

## Purpose

Say what one registered template is, keep it in step with its repository, and show what it asks of whoever adds it to a stack. A sync reads the template's code from GitHub again, at the commit its branch or tag points at now, and keeps that commit as a revision, unless the template is the same in it. Commits in between aren't kept. Which revision is the latest is in [The templates openplan has](../../backend/templates/catalogue/spec.md). openplan also syncs a template by itself when the branch it follows has a new commit, unless automatic sync is off.

The page is `/templates/<id>`, with a Variables and a Revisions tab, and opens on Variables. Anyone with a role on the platform or on any stack can open it, and only platform editors and admins can change the template there.

## Requirements

### Requirement: Say what the template is, and where its code is

The page MUST show the template's name, description and tags, and where its code is.

#### Scenario: What it is called

- **WHEN** the latest revision has a template.yaml, a file in the template's folder, and it gives a name
- **THEN** the template goes by that name

#### Scenario: No name of its own

- **WHEN** the latest revision has no template.yaml
- **THEN** the template goes by the last part of its folder, such as vpc for modules/vpc, or by its repository when its code is at the top of it

#### Scenario: What it is for

- **WHEN** the latest revision's template.yaml gives a description or tags
- **THEN** the page shows them

#### Scenario: No description, and you may change it

- **WHEN** a template with a latest revision has no description, and you may change the template
- **THEN** the page says that it has none

#### Scenario: No description, and you may only look

- **WHEN** a template with a latest revision has no description, and you may not change the template
- **THEN** the page doesn't mention it

#### Scenario: Where its code is

- **WHEN** you open the page
- **THEN** it names the repository, the folder and the branch or tag the template follows, and each links to GitHub

#### Scenario: Code at the top of its repository

- **WHEN** the template's code is at the top of its repository, not in a folder
- **THEN** the page says repository root in place of the folder

#### Scenario: A template that isn't there

- **WHEN** the address names a template that was deleted, or never registered
- **THEN** the page says that it isn't registered, and leads back to Templates

### Requirement: Say how its last sync went

The page MUST say how the template's last sync went, whoever started it.

#### Scenario: A sync that brought in a new commit

- **WHEN** the last sync was of the branch or tag the template follows, and gave the template a new latest revision
- **THEN** the page says which commit it synced, and how long ago

#### Scenario: A sync that found nothing new

- **WHEN** the last sync was of the branch or tag the template follows, succeeded, and left the template's latest revision as it was
- **THEN** the page says that the template is up to date, at which commit, and how long ago that was

#### Scenario: A sync that is going

- **WHEN** the template is syncing
- **THEN** the page says so, and when the sync started

#### Scenario: A sync that stalled

- **WHEN** the last sync hasn't ended 30 minutes after it was asked for
- **THEN** the page says that it stalled and when it started, and tells you to sync again if you may

#### Scenario: Another branch or tag that synced

- **WHEN** the last sync was of another branch or tag, registered into this template, and it succeeded
- **THEN** the page names that branch or tag, so the sync doesn't read as the template's own

#### Scenario: Another branch or tag that failed

- **WHEN** the last sync was of another branch or tag, registered into this template, and it failed although GitHub showed openplan the repository
- **THEN** the page names that branch or tag, so the failure doesn't read as the template's own

#### Scenario: Another branch or tag that stalled

- **WHEN** the last sync was of another branch or tag, registered into this template, and it stalled
- **THEN** the page names that branch or tag, so the stall doesn't read as the template's own

#### Scenario: openplan loses track of it

- **WHEN** openplan has begun a sync, and the page can't find out how it went
- **THEN** it says that the sync may still finish, and to reload the page to see

### Requirement: Say what went wrong with a sync, and what to do

When the last sync failed, the page MUST say why, to everyone who can open it. When it knows how to put it right, it MUST say that too.

#### Scenario: No such branch or tag

- **WHEN** the last sync failed because the repository has no branch or tag by that name
- **THEN** the page says so, and says to push it to GitHub, or to change the branch or tag the template follows

#### Scenario: A repository GitHub won't show

- **WHEN** the last sync failed because GitHub won't show openplan the repository
- **THEN** the page says that openplan can't find it, and says what to do if it is private (ask a GitHub organization admin to install the openplan GitHub App on it) and if it was renamed (register it under its new name)

#### Scenario: No such folder

- **WHEN** the last sync failed because the repository no longer has the template's folder at that branch or tag
- **THEN** the page says so, and says to restore it, or to register the module at its new path

#### Scenario: An error in the module

- **WHEN** the last sync failed because the module's code can't be read, for example because of a mistake in one of its files
- **THEN** the page says so, gives the error under Show details, and says to fix it and sync again

#### Scenario: Any other reason

- **WHEN** the last sync failed for any other reason
- **THEN** the page says that it failed and when, and gives the reason

#### Scenario: Nothing to add to a stack yet

- **WHEN** no sync of the template has succeeded, and the last one stalled, or failed for a reason other than a missing branch, tag or folder, a repository GitHub won't show, or an error in the module
- **THEN** the page also says that the template has no revision yet, so stacks can't add it

#### Scenario: Someone who may only look

- **WHEN** the last sync failed, and you may not change the template
- **THEN** you are told why all the same

### Requirement: Let the right people change it

The page MUST let someone who may change the template sync it, change the branch or tag it follows, and delete it. It MUST offer none of these to anyone else.

#### Scenario: Someone who may change it

- **WHEN** you may change the template
- **THEN** Delete, Change ref (the branch or tag it follows) and Sync are offered

#### Scenario: Someone who may not change it

- **WHEN** you can open the page but may not change the template
- **THEN** none of the three is offered

#### Scenario: Syncing it

- **WHEN** you press Sync, and the branch or tag the template follows has a new commit that can be used and in which the template is different from its latest revision
- **THEN** the page says that commit is synced, and it becomes the template's latest

#### Scenario: Changing its ref

- **WHEN** you change the ref to another branch or tag
- **THEN** the page names the new one, and says that it is syncing

### Requirement: Say what a change does to stacks

Before you change the ref, or delete a template that has a latest revision, the page MUST say what that does to stacks.

#### Scenario: Before you change the ref

- **WHEN** you choose Change ref
- **THEN** it opens on the branch or tag the template follows, and says that stacks stay on their revision until someone changes it

#### Scenario: Before you delete it

- **WHEN** you choose Delete, and the template has a latest revision
- **THEN** the question says that stacks can no longer add it, and that its revisions go with it

### Requirement: Never delete a template a stack still has

A template MUST NOT be deleted while a stack has it installed, and the page MUST say what to do about it.

#### Scenario: A stack still has it

- **WHEN** you confirm Delete, and the template is on a stack and isn't destroyed there
- **THEN** it isn't deleted, and the page says that a stack still has it, and to destroy it there first

#### Scenario: Every stack destroyed it

- **WHEN** you confirm Delete, and every stack that had the template has destroyed it
- **THEN** it is deleted

### Requirement: Show what it asks for

Variables MUST show every variable of the template's latest revision.

#### Scenario: What it takes

- **WHEN** you open Variables, and the template takes variables
- **THEN** each is listed, in order of name, with its type, whether a value is required or optional, and its description

#### Scenario: Another branch has a newer revision

- **WHEN** the template has a newer revision, from another branch, than its latest
- **THEN** the variables are those of its latest

#### Scenario: A sensitive variable

- **WHEN** a variable is sensitive
- **THEN** it is marked sensitive

#### Scenario: A variable with no type

- **WHEN** the module gives a variable no type
- **THEN** its type reads any

#### Scenario: A template that takes nothing

- **WHEN** the latest revision takes no variables
- **THEN** the page says so

#### Scenario: Nothing synced yet

- **WHEN** no sync of the template has succeeded yet
- **THEN** neither Variables nor Revisions is offered

### Requirement: Show every revision

Revisions MUST list every revision of the template, whatever its branch, and say which is the latest.

#### Scenario: The order of the list

- **WHEN** you open Revisions
- **THEN** the newest revision comes first, and each goes by its commit's subject line, the first line of its message

#### Scenario: Hundreds of revisions

- **WHEN** a template has hundreds of revisions
- **THEN** every one is in the list, with nothing to press for more

#### Scenario: Where a revision came from

- **WHEN** a revision is listed
- **THEN** its row gives its commit, which links to GitHub, the branch or tag it came from, and how long ago it was registered

#### Scenario: Which is the latest

- **WHEN** another branch has a newer revision than the template's latest
- **THEN** the template's latest is marked latest, and the newer one isn't

#### Scenario: A commit that can't be read

- **WHEN** a sync fails because of an error in the module
- **THEN** that commit isn't listed, and the template's latest stays the one it was

#### Scenario: What stacks stay on

- **WHEN** you open Revisions
- **THEN** it says that a stack keeps the revision it was added with until someone changes it

#### Scenario: A commit with no subject line

- **WHEN** a revision's commit has no subject line
- **THEN** its row gives the commit alone

## Why These Decisions

**Change ref says that stacks stay on their revision** (owner, 2026-11-04): it is the one thing the page can't show otherwise.

**Each revision is one line, the way hosting services list deployments** (owner, 2026-11-30).
