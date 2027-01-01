# Stack page

## Purpose

Be the stack's home: its templates always in view, with one of them, or one of the stack's sections, open beside them. The page is `/stacks/<id>`, and it stays around every page under that address. It is open to anyone who can see the stack.

## Requirements

### Requirement: Say which stack you are in

The page MUST show the stack's name on every page under it, with its tags, and its slug when that isn't the one its name gives (a slug is a stack's short name, in small letters, digits and hyphens, which openplan makes from its name unless someone gives it another).

#### Scenario: On a page under the stack

- **WHEN** you open one of the stack's templates or sections
- **THEN** the stack's name is still at the top

#### Scenario: A stack with tags

- **WHEN** the stack has tags
- **THEN** they are under its name

#### Scenario: A stack with a slug of its own

- **WHEN** the stack's slug isn't the one its name gives
- **THEN** the slug is under its name

#### Scenario: A slug the name gives

- **WHEN** the stack's slug is the one its name gives
- **THEN** the slug isn't shown

### Requirement: Keep the stack's templates in view

The page MUST list the stack's templates beside whatever is open, and mark the one that is open.

#### Scenario: On one of the stack's sections

- **WHEN** you open one of the stack's sections, such as Cloud credentials
- **THEN** the stack's templates are still listed, and none is marked as open

#### Scenario: The template that is open

- **WHEN** a template is open
- **THEN** its row in the list is marked

#### Scenario: Which branch a template is on

- **WHEN** a template is listed
- **THEN** its row names the branch or tag that the revision it is set to came from

#### Scenario: A stack with no templates

- **WHEN** the stack has no templates
- **THEN** the page says so

### Requirement: Say where each template stands

When you open the stack, and once what needs attention has loaded, each row MUST say what a run of its template that is going is doing, in the word the list of runs has for it (or destroying, once a destroy has begun to remove things), and otherwise whether the template was applied, waits for approval or failed, and how long ago. It MUST mark a template that needs a person.

#### Scenario: A run that is going

- **WHEN** a template is being planned or applied
- **THEN** its row says planning or applying, whatever was applied before

#### Scenario: The first apply is going

- **WHEN** a template that was never applied is being applied
- **THEN** its row says applying, rather than Never applied

#### Scenario: A run that hasn't begun

- **WHEN** a template's run is queued, or its plan was approved and the apply hasn't begun
- **THEN** its row says queued, or approved

#### Scenario: A template that was applied

- **WHEN** a template was applied, and no run of it since failed, found nothing to change, waits for approval or is going
- **THEN** its row says Applied, with how long ago that was

#### Scenario: A run that found nothing to change

- **WHEN** a template's last run was a plan or an apply that found nothing to change
- **THEN** its row says Applied, with how long ago that run was

#### Scenario: A plan that waits

- **WHEN** a template's plan waits for approval
- **THEN** its row says how long ago it was planned, rather than when it was applied

#### Scenario: A plan, an apply or a destroy that failed

- **WHEN** a template's last run was a plan or an apply that failed, or its destroy stopped partway and no new one waits for approval or is under way
- **THEN** its row says how long ago it failed, rather than when it was applied

#### Scenario: A template nobody has applied

- **WHEN** no run of a template ever applied it, failed or found nothing to change, and none waits for approval or is going
- **THEN** its row says Never applied

#### Scenario: A template being destroyed

- **WHEN** you open the stack while what a template made is being destroyed
- **THEN** its row says destroying, and neither that it was applied nor when

#### Scenario: A template that needs a person

- **WHEN** a template's plan waits, its last run was a plan or an apply that failed, or its destroy stopped partway and no new one is under way
- **THEN** its row is marked with which: plan to approve, plan failed, apply failed or destroy failed

#### Scenario: A failed destroy, about to be tried again

- **WHEN** a template's destroy stopped partway and the plan to destroy it again waits for approval
- **THEN** its row is marked destroy failed, and says that one more thing needs a person

### Requirement: Keep every row up to date

The page MUST show what happens to every template of the stack without a reload, whichever template is open.

#### Scenario: The open template is applied

- **WHEN** an apply of the template that is open succeeds
- **THEN** its row says it was applied, without a reload

#### Scenario: An apply ends on another template

- **WHEN** an apply succeeds on a template that isn't open
- **THEN** its row says it was applied, without a reload

#### Scenario: A run on another template fails

- **WHEN** a run fails on a template that isn't open
- **THEN** its row says it failed, without a reload, and doesn't go back first to what it said before the run

#### Scenario: A run someone else starts

- **WHEN** someone else starts a run on a template of the stack
- **THEN** within about 30 seconds its row says what the run is doing, without a reload

#### Scenario: A plan starts to wait on another template

- **WHEN** a plan starts to wait for approval on a template that isn't open
- **THEN** its row is marked within about 30 seconds, without a reload

### Requirement: Find one template among many

The filter MUST narrow the list to the templates whose name holds what you type.

#### Scenario: Filter by name

- **WHEN** you type part of a template's name in the filter, in capitals or not
- **THEN** that template stays in the list, and those whose name doesn't hold it go

#### Scenario: No match

- **WHEN** no template's name holds what you typed
- **THEN** the list says that none matches

### Requirement: Open on what waits for you

At `/stacks/<id>` itself, the page MUST open on a template with a plan to approve, or else on one whose destroy failed, before any other.

#### Scenario: A plan to approve

- **WHEN** you open the stack while a template's plan waits for approval, or was approved and isn't applied yet
- **THEN** the page opens on that template, or on the first in the list when there are several

#### Scenario: A destroy that failed

- **WHEN** you open the stack, no plan waits or is being applied, and a template's destroy stopped partway
- **THEN** the page opens on that template, or on the first in the list when there are several

#### Scenario: Nothing needs a person

- **WHEN** you open the stack, nothing on it needs a person, and no plan is being applied
- **THEN** the page opens on the first template in the list

### Requirement: Keep your place

Until you leave it, the page MUST keep the template it opened on, for as long as that template is on the stack. When you choose another template, it MUST keep your tab, and MUST NOT bring along what you typed.

#### Scenario: The plan it opened on is approved

- **WHEN** the page opened on a template because its plan waited, and someone approves that plan while you are still there
- **THEN** that template stays open

#### Scenario: The template it opened on is gone

- **WHEN** the page opened on a template you didn't choose yourself, and that template leaves the stack
- **THEN** the page moves to the template it would now open on

#### Scenario: Choosing another template

- **WHEN** you choose another template while one is open
- **THEN** it opens on the same tab

#### Scenario: Something you typed and didn't send

- **WHEN** you type a value in Variables or tick Auto apply, and choose another template before you save or start a run
- **THEN** the other template shows its own values, and Auto apply isn't ticked there

#### Scenario: Going back

- **WHEN** you choose one template, then another, and go back in the browser
- **THEN** the first of the two is open again

#### Scenario: Choosing a template from one of the stack's sections

- **WHEN** you choose a template while one of the stack's sections is open
- **THEN** it opens on Runs, even from a section that has the same name as a tab, such as Cloud credentials

### Requirement: Lead to the stack's sections

The page MUST link to the stack's Cloud credentials, and to its Environment, Access and Settings when you manage the stack's access.

#### Scenario: Someone who manages the stack's access

- **WHEN** you manage the stack's access
- **THEN** Environment, Cloud credentials, Access and Settings are offered

#### Scenario: Someone who only views the stack

- **WHEN** you can see the stack but don't manage its access
- **THEN** Cloud credentials is offered, and Environment, Access and Settings are not

#### Scenario: The section that is open

- **WHEN** one of the stack's sections is open
- **THEN** its link is marked, and on a template none is

### Requirement: Offer to add a template

The page MUST offer Add template to someone who may operate the stack, and to no one else.

#### Scenario: Someone who may operate the stack

- **WHEN** you may operate the stack
- **THEN** Add template is offered

#### Scenario: Someone who may only look

- **WHEN** you may see the stack but not operate it
- **THEN** Add template isn't offered

#### Scenario: An empty stack

- **WHEN** you open a stack that has no templates, and you may operate it
- **THEN** Add template is offered beside the list too, where a template would be

### Requirement: Lead back to where you came from

The page MUST lead back to the list of stacks, with what you searched for still there.

#### Scenario: Back to stacks

- **WHEN** you choose Back to stacks
- **THEN** the Stacks page opens, with what you searched for still there, unless you left Stacks or reloaded in between

## Why These Decisions

**Back to stacks sits at the top of the list of templates, and there is no breadcrumb** (owner, 2026-12-03): the breadcrumb above the stack's name pushed everything under it down as you went from the list of stacks into one.
