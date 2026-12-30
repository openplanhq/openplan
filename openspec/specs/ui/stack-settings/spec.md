# Stack settings

## Purpose

Delete a stack, or say what is in the way. When a stack can be deleted is in [Deleting a stack](../../backend/stacks/deleting/spec.md). The page is `/stacks/<id>/settings`, open to those who manage the stack's access: its owners and platform admins.

## Requirements

### Requirement: Keep deleting away from everyday work

Deleting a stack MUST be a step away from the pages where its templates are planned and applied, and the question before it MUST name the stack.

#### Scenario: On the stack's own page

- **WHEN** you may delete the stack and look at one of its templates
- **THEN** nothing there deletes the stack, and the stack's Settings leads to where it is done

#### Scenario: Pressing Delete

- **WHEN** you press Delete
- **THEN** the page asks whether to delete the stack, by its name

#### Scenario: Changing your mind

- **WHEN** you cancel
- **THEN** the question goes and the stack stays

### Requirement: Say what a delete takes and what it leaves

Before you confirm, the page MUST say what goes for good and what stays behind in AWS.

#### Scenario: What the question says

- **WHEN** the page asks whether to delete the stack
- **THEN** it says that nobody will be able to open the stack or its runs again, that its Environment and AWS connections are erased, that this can't be undone, and that roles made for it in AWS stay until you delete them there

### Requirement: Say what is in the way

When openplan refuses to delete the stack because a template is in the way, the page MUST name every such template and lead to what to do about it.

#### Scenario: A template in the way

- **WHEN** you confirm, and openplan refuses because a template is in the way
- **THEN** the stack isn't deleted, and the page says it can't be deleted yet

#### Scenario: Several templates in the way

- **WHEN** more than one template is in the way
- **THEN** the page lists each of them

#### Scenario: What to do about each

- **WHEN** the page lists a template in the way
- **THEN** its line says what to do and links to where: destroy it, destroy it again if its destroy failed, wait for its run to finish, or approve or discard its plan

#### Scenario: A template added since the page was opened

- **WHEN** a template in the way was added after you opened the page
- **THEN** it is named as the list of templates names it

### Requirement: Say how it ended

A delete you confirm MUST take you to the Stacks page once the stack is gone, if you are still here. When it fails, the page MUST say why.

#### Scenario: Going back

- **WHEN** you go back in the browser after deleting a stack
- **THEN** you don't come back to its Settings

#### Scenario: It was already gone

- **WHEN** you confirm, and someone else has deleted the stack first, or your access to it has ended
- **THEN** you are on the Stacks page, which says the stack is no longer there for you, and that it was deleted or your access ended

#### Scenario: You left while it was being deleted

- **WHEN** you confirm, and open a page outside the stack before it is deleted
- **THEN** you stay on that page

#### Scenario: The delete fails

- **WHEN** the delete fails, and neither a template in the way nor the stack being gone already is why
- **THEN** the page says that the stack couldn't be deleted, and why
