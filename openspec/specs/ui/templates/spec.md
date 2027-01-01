# Templates

## Purpose

List every registered template, and say which ones openplan couldn't sync. A sync reads a template's code from GitHub again, at the commit its branch or tag points at now, and keeps that commit as a revision, which stacks can then add, unless the template is the same in it. Commits in between aren't kept. Which revision is the latest is in [The templates openplan has](../../backend/templates/catalogue/spec.md). The page is `/templates`, open to anyone with a role on the platform or on any stack.

## Requirements

### Requirement: List every template

The page MUST list every registered template by name, the ones no stack can add yet included, and lead to each one's page.

#### Scenario: The order of the list

- **WHEN** the templates are listed
- **THEN** they are in alphabetical order, capitals or not, and of those that share a name the one registered last comes first

#### Scenario: Hundreds of templates

- **WHEN** there are hundreds of templates
- **THEN** every one is in the list, with nothing to press for more

#### Scenario: A template that never synced

- **WHEN** no sync of a registered template has succeeded yet
- **THEN** it is listed all the same, with no commit

#### Scenario: Opening a template

- **WHEN** you choose a template's name
- **THEN** its page opens

### Requirement: Tell apart templates that share a name

The page MUST tell apart templates that go by the same name.

#### Scenario: A name that templates share

- **WHEN** two or more templates go by the same name
- **THEN** each name is followed by the part of its repository or folder that tells it from the others

#### Scenario: A name no other template has

- **WHEN** no other template goes by a template's name
- **THEN** nothing follows the name

### Requirement: Say where a template comes from

The page MUST say where each template's code is, which branch or tag it follows, and which commit it is on.

#### Scenario: Where its code is

- **WHEN** a template is listed
- **THEN** its repository and folder are under its name, and link to that folder on GitHub at the branch or tag it follows

#### Scenario: Code at the top of its repository

- **WHEN** a template's code is at the top of its repository, not in a folder
- **THEN** the repository alone is under its name

#### Scenario: What it follows

- **WHEN** a template is listed
- **THEN** its row names the branch or tag it follows, and links to it on GitHub

#### Scenario: The commit it is on

- **WHEN** a template has a latest revision
- **THEN** its row gives that revision's commit, and links to it on GitHub, even while a later sync is going or has failed

#### Scenario: Another branch or tag to follow

- **WHEN** a template that has a latest revision was just told to follow another branch or tag, and no commit of it has synced yet
- **THEN** its row names the new one, beside the commit the template is still on

### Requirement: Say how a template's last sync went

When a template's last sync was of the branch or tag it follows, the page MUST say when it succeeded, or that it failed, stalled or is going. While there is nothing of the template to add to a stack, a sync that is going MUST read as no revision. Why a sync failed is on the template's own page.

#### Scenario: A sync that succeeded

- **WHEN** a template's last sync succeeded
- **THEN** its row says how long ago that was

#### Scenario: A sync that failed

- **WHEN** a template's last sync failed
- **THEN** its row says sync failed, in place of the time

#### Scenario: A sync that stalled

- **WHEN** a template's last sync hasn't ended 30 minutes after it was asked for
- **THEN** its row says sync stalled, in place of the time

#### Scenario: A sync that is going

- **WHEN** a template that has a latest revision is syncing
- **THEN** its row says syncing, in place of the time

#### Scenario: A first sync that is going

- **WHEN** a template is syncing, and no sync of it has succeeded yet
- **THEN** its row says no revision, since there is nothing of it to add to a stack yet

### Requirement: Find one template among many

The filter MUST find a template by its name, its repository or folder, the branch or tag it follows, its description or its tags.

#### Scenario: What you type

- **WHEN** you type in the filter
- **THEN** the list holds only the templates that have what you typed in one of these, in capitals or not

#### Scenario: Where it matched

- **WHEN** a template matches by its name, its repository or folder, or the branch or tag it follows
- **THEN** the letters that matched are marked in its row

#### Scenario: Coming back to the list

- **WHEN** you open a template from a filtered list, and go back from it to the list
- **THEN** the filter is still set

#### Scenario: No match

- **WHEN** no template matches
- **THEN** the page says so, rather than that there are no templates

### Requirement: Say where templates come from

The page MUST offer Register template to someone who may register one. When there is no template, it MUST say what to do, or where templates come from.

#### Scenario: Someone who may register templates

- **WHEN** you may register templates
- **THEN** Register template is offered above the list

#### Scenario: Someone who may only look

- **WHEN** you can see the templates but not register one
- **THEN** Register template is not offered

#### Scenario: No templates, and you may register one

- **WHEN** there are no templates and you may register one
- **THEN** the page says what registering one is for, and offers Register template

#### Scenario: No templates, and you may not register one

- **WHEN** there are no templates and you may not register one
- **THEN** the page says that templates appear once someone who can publish registers one

## Why These Decisions

**The templates are a list the width of the page, and each has a page of its own** (owner, 2026-12-18).

**Templates that share a name are told apart by a tag beside it** (owner, 2026-12-19).

**The links to GitHub have no arrow here** (owner, 2026-12-19): in a dense list, an arrow on every value would be noise. A screen reader is still told that each opens in a new tab.
