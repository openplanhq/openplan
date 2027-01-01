# Changing a stack

## Purpose

What becomes of a stack when its name, slug or tags change, and what never does. Who may change them is in [What each role may do](../../auth/roles/spec.md). A slug is a stack's short name, in small letters, digits and hyphens, which openplan makes from its name unless someone gives it another.

## Requirements

### Requirement: Change only what was asked

The system MUST change the name, the slug and the tags each on its own, and leave alone what it wasn't given.

#### Scenario: Only the tags

- **WHEN** someone changes a stack's tags and nothing else
- **THEN** the stack has those tags and no others, and keeps its name and its slug

#### Scenario: Two people at once

- **WHEN** one person changes a stack's name while another changes its tags
- **THEN** the stack has both changes

#### Scenario: Someone who may not

- **WHEN** someone who can see a stack, but doesn't own it and isn't a platform admin, tries to change it
- **THEN** it is refused, and nothing changes

### Requirement: Keep the slug in step with the name

A slug made from the name MUST change with it. A slug someone gave MUST stay until someone changes it.

#### Scenario: A slug nobody gave

- **WHEN** a stack whose slug comes from its name gets another name and no slug
- **THEN** its slug is the one the new name gives

#### Scenario: A slug someone gave

- **WHEN** a stack with a slug of its own gets another name and no slug
- **THEN** it keeps its slug

#### Scenario: Back to the name's

- **WHEN** someone empties the slug of a stack that has one of its own
- **THEN** its slug is the one its name gives

### Requirement: Refuse what a new stack would be refused

The system MUST hold a change to the rules for a new stack, and change nothing when it refuses one.

#### Scenario: A rule broken

- **WHEN** the name is empty, or the slug or a tag has a character it can't have
- **THEN** it is refused for the reasons a new stack would be, and nothing changes

#### Scenario: Another stack's slug

- **WHEN** the slug given, or the one the new name gives, is another stack's
- **THEN** it is refused, and nothing changes

#### Scenario: Its own slug again

- **WHEN** the slug given is the one the stack has
- **THEN** that is no clash

### Requirement: Move nothing the stack runs

A change MUST leave alone everything the stack has already made.

#### Scenario: A template already on the stack

- **WHEN** the slug changes, and a template that was on the stack before is planned or applied
- **THEN** it works on the Terraform workspace it had, and so on the state it had

#### Scenario: A template added afterwards

- **WHEN** the slug changes, and a template is added to the stack
- **THEN** its workspace is named after the new slug

#### Scenario: AWS roles already made

- **WHEN** the name changes, and a template of a stack that is connected to AWS runs
- **THEN** it signs in with the roles it had

#### Scenario: A link to the stack

- **WHEN** someone opens a link to the stack from before the change
- **THEN** it leads to the stack

## Why These Decisions

**Everything about a stack can be changed** (owner, 2027-01-01): a typo shouldn't take destroying what the stack runs to fix. It was first left out (owner, 2026-12-23).

**Workspaces and AWS roles keep the old name in theirs:** renaming a workspace would part a template from its state, and a role's name is in the trust that AWS holds.
