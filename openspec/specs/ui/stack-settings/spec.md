# Stack settings

## Purpose

Change what a stack is called and tagged, delete it, or say what is in the way. What a change does, and what it leaves alone, is in [Changing a stack](../../backend/stacks/changing/spec.md), and when a stack can be deleted in [Deleting a stack](../../backend/stacks/deleting/spec.md). The page is `/stacks/<id>/settings`, open to those who manage the stack's access: its owners and platform admins.

## Requirements

### Requirement: Let you change the name, slug and tags

The page MUST let you change the stack's name, slug and tags, with the fields Create stack has.

#### Scenario: Pressing Edit

- **WHEN** you press Edit
- **THEN** the fields open in place, with the name, slug and tags the stack has, and you are in Name

#### Scenario: A slug the name gives

- **WHEN** you press Edit, and the stack's slug is the one its name gives
- **THEN** Slug is empty, and shows in grey the slug the name gives as you type it

#### Scenario: Nothing changed yet

- **WHEN** what is in the fields is what the stack has, or the name is empty
- **THEN** it can't be saved

#### Scenario: Saving

- **WHEN** you change something and save it
- **THEN** the fields close, and the page shows the stack as it is now

#### Scenario: Closing without saving

- **WHEN** you cancel
- **THEN** the fields close, nothing has changed, and the focus is on Edit

#### Scenario: A refused change

- **WHEN** openplan refuses what you changed
- **THEN** the fields stay open as you typed them, and each reason is under the field or the tag it is about

#### Scenario: Someone else's change meanwhile

- **WHEN** someone else changes the stack's tags while you change its name, and you save
- **THEN** the stack has both changes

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
