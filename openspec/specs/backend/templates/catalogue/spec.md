# The templates openplan has

## Purpose

What happens to a template once it is registered: how it keeps up with its repository, which of its revisions a stack can use, and when it can be deleted. A revision is a commit of the template that openplan has read. A template's latest revision is the one last synced from the branch or tag it followed at the time. Who may change templates is in `backend/auth/roles`, and who can read them is in `backend/auth/visibility`.

## Requirements

### Requirement: Keep up with the branch a template follows

Unless it is set otherwise, the system MUST look every 5 minutes or so whether the branches its templates follow have moved, and sync the templates whose branch has.

#### Scenario: The branch has moved

- **WHEN** openplan finds the branch a template follows at a commit it hasn't tried yet, and no sync of the template is under way
- **THEN** it syncs the template by itself, and nobody has to ask for it

#### Scenario: A commit that can't be used

- **WHEN** a sync that openplan started by itself found that the commit can't be used, such as for an error in a file
- **THEN** openplan leaves that commit alone, until the branch moves or someone syncs the template

#### Scenario: A sync that failed on the way

- **WHEN** a sync that openplan started by itself failed for a reason that may pass by itself, such as GitHub being out of reach, and the branch is still at that commit
- **THEN** openplan tries it again the next time it looks

#### Scenario: No such branch

- **WHEN** a template's repository has no branch of the name it follows, such as when it follows a tag
- **THEN** openplan starts no sync of it by itself

#### Scenario: A repository that can't be reached

- **WHEN** openplan can't find out where the branches of one repository are
- **THEN** it still syncs the templates of the others whose branch has moved

#### Scenario: Set otherwise

- **WHEN** the api is started with another time between looks, or with 0
- **THEN** openplan looks that often, or never

### Requirement: Keep other branches out of the latest

Once a template has a latest revision, syncing a branch or tag that it doesn't follow MUST NOT change which one that is.

#### Scenario: Another branch or tag

- **WHEN** someone registers a template again from a branch or tag that it doesn't follow, the template has a latest revision, and the commit there can be used and is new to it
- **THEN** the commit becomes one of its revisions, and its latest revision and the branch or tag it follows stay as they were

### Requirement: Leave stacks on the revision they have

A sync MUST NOT change which revision of a template a stack has. Only someone who may change it on that stack does.

#### Scenario: A new revision

- **WHEN** a sync gives a template a new latest revision, from the branch it follows or from another it was set to follow
- **THEN** the stacks that have the template stay on the revision they had, a plan that waits there still waits, and no run starts

#### Scenario: Someone moves a stack

- **WHEN** someone who may change the revision of a template on a stack does so
- **THEN** no run starts by itself, and the next one someone starts is of the new revision

### Requirement: Let a stack use any active revision

A stack MUST be able to have any active revision of any template, and no other. A revision is active when openplan has found that it can be used.

#### Scenario: Not the latest

- **WHEN** someone who may add a template to a stack picks an active revision that isn't the template's latest, such as an earlier one or one from another branch, and the rest of what they fill in is right
- **THEN** the template is added at that revision

#### Scenario: A revision that isn't active

- **WHEN** someone adds a template to a stack, or changes its revision there, and picks a revision that isn't active
- **THEN** it is refused, and the stack stays as it was

#### Scenario: A revision of another template

- **WHEN** someone changes the revision of a template on a stack, and picks a revision of another template
- **THEN** it is refused, and the template stays on the revision it had

#### Scenario: A commit that can't be read

- **WHEN** a sync can't read a template at a commit, because its folder isn't there or a file in it has an error
- **THEN** the commit doesn't become a revision, the sync says what is wrong, and the template keeps the latest revision it had

### Requirement: Keep a template that a stack has

The system MUST refuse to delete a template while a stack has it.

#### Scenario: On a stack

- **WHEN** someone deletes a template that is on a stack, even if nothing was ever applied there
- **THEN** it is refused, and the template stays

#### Scenario: A destroy that stopped partway

- **WHEN** someone deletes a template whose destroy on a stack failed after it had begun
- **THEN** it is refused, and the template stays

#### Scenario: Destroyed on every stack

- **WHEN** someone who may delete templates deletes one that every stack that had it has destroyed
- **THEN** it is deleted, and the runs those stacks had of it stay

#### Scenario: Its stack was deleted

- **WHEN** someone who may delete templates deletes one that only a deleted stack had
- **THEN** it is deleted

## Why These Decisions

**No stack moves by itself** (owner, 2026-12-21): a stack gets a new revision of a template only when a person picks it.

**A template syncs by itself** (owner, 2026-12-21): whoever merged a fix had to remember to sync the template too, and until someone did, stacks could only get the old commit.

**Another branch never becomes the latest** (owner, 2026-11-30): the latest is what openplan offers first, and that shouldn't be a commit nobody has merged.
