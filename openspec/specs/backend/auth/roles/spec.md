# Roles

## Purpose

What each role allows on a stack and on the platform, and how roles work together. The platform is openplan as a whole: every stack and every template. What an action needs besides the role, such as a plan that still waits for approval, isn't here. What people can see is in `backend/auth/visibility`, and who may give a role is in `backend/auth/changing-access`.

## Requirements

### Requirement: Each role on a stack adds to the one below it

A stack MUST have four roles, viewer, operator, approver and owner, each allowing what those before it do and more.

#### Scenario: A viewer

- **WHEN** someone's only role is viewer of a stack
- **THEN** they can see the stack, the values given to its templates' variables, its AWS connections, its runs, and each run's planned changes and logs, and can change nothing on it

#### Scenario: An operator

- **WHEN** someone is an operator of a stack
- **THEN** they can also add a template to it, change a template's variables and revision, start a plan, start an apply or a destroy that has to be approved before it changes anything, discard a plan, and end a run that nothing is at work on any more

#### Scenario: An approver

- **WHEN** someone is an approver of a stack
- **THEN** they can also approve a plan, and start an apply that skips the approval

#### Scenario: An owner

- **WHEN** someone is an owner of a stack
- **THEN** they can also see and change who has a role on it, list, add and delete the secrets and variables in its Environment and in its templates', connect and disconnect AWS, change the stack's name, slug and tags, and delete the stack

#### Scenario: What a higher role on the stack adds

- **WHEN** someone whose only role is on a stack asks there for something listed here under a role above theirs
- **THEN** they are told that it isn't permitted, and nothing changes

### Requirement: Each role on the platform adds to the one below it

The platform MUST have three roles, viewer, editor and admin, each allowing what those before it do and more.

#### Scenario: A platform viewer

- **WHEN** someone's only role is viewer of the platform
- **THEN** they can see every stack as its own viewer does, and every template, and can change none of them

#### Scenario: A platform editor

- **WHEN** someone is an editor of the platform
- **THEN** they can also create a stack, register a template, and sync any template, change the branch or tag it follows, and delete it, whoever registered it

#### Scenario: A platform editor on someone else's stack

- **WHEN** a platform editor has no role on a stack
- **THEN** they can see it, and change nothing on it

#### Scenario: A platform admin

- **WHEN** someone is an admin of the platform
- **THEN** they can also do everything an owner can, on every stack, and see and change who has a role on the platform

#### Scenario: What a higher role on the platform adds

- **WHEN** someone whose only role is on the platform asks for something listed here under a role above theirs
- **THEN** they are told that it isn't permitted, and nothing changes

### Requirement: A role counts where it was given

Apart from letting someone read the templates, a role on a stack MUST count on that stack alone. A role on the platform MUST count on every stack.

#### Scenario: Another stack

- **WHEN** someone whose only role is on one stack, even as its owner, asks for another stack or for anything on it, or tries to change it
- **THEN** they get the answer they would get if it didn't exist

#### Scenario: The platform

- **WHEN** someone who has roles on stacks only, even as an owner, tries to create a stack, change a template, or see or change who has a role on the platform
- **THEN** they are told that it isn't permitted

#### Scenario: A stack created later

- **WHEN** a stack is created after someone was given a role on the platform
- **THEN** their role counts on it too

### Requirement: Roles add up

Someone with more than one role MUST be allowed what any of them allows.

#### Scenario: A lower role beside a higher one

- **WHEN** a platform admin is also a viewer of a stack
- **THEN** they can still do everything on it that an admin can

#### Scenario: Two roles that differ

- **WHEN** a platform viewer is also an operator of a stack
- **THEN** they can see every stack, and start runs on that one

### Requirement: Nothing without a role

The system MUST refuse anything that needs a role to a person who has none that allows it.

#### Scenario: Someone with no role

- **WHEN** someone who is signed in has no role
- **THEN** they can see who they are signed in as, which version of openplan runs, and the work openplan has queued for them. Their lists of stacks and of what needs attention are empty, and anything that needs a role is refused

### Requirement: Go by the roles of the moment

The system MUST decide each request by the roles the person has at that time, not by those they had when they signed in or at an earlier request.

#### Scenario: A role is given

- **WHEN** someone who is signed in is given a role
- **THEN** it counts from their next request, without signing in again

#### Scenario: A role is taken away

- **WHEN** someone's only role is taken away, on a stack or on the platform
- **THEN** it no longer counts at their next request

#### Scenario: A role is lowered

- **WHEN** someone whose only role is owner of a stack is made its viewer
- **THEN** their next request can only do what a viewer may

### Requirement: Never take a failed check for an answer

When the system can't find out whether someone may do what they ask, it MUST NOT do it, and MUST NOT say that they may not.

#### Scenario: A check that fails

- **WHEN** openplan can't look up whether someone may do what they ask
- **THEN** the request fails as openplan's fault, not as one that isn't permitted, and nothing changes

#### Scenario: A check without an answer

- **WHEN** a check of what someone may do has had no answer for 30 seconds
- **THEN** it counts as one that failed

### Requirement: No other roles

The system MUST refuse to give a role that a stack, or the platform, doesn't have.

#### Scenario: A platform role on a stack

- **WHEN** an owner of a stack tries to make someone its admin
- **THEN** it is refused, and that person's role stays as it was

#### Scenario: A stack's role on the platform

- **WHEN** a platform admin tries to make someone the platform's owner
- **THEN** it is refused, and that person's role stays as it was

#### Scenario: A made-up role

- **WHEN** someone who manages access tries to give a role that isn't one of those here
- **THEN** it is refused, and that person's role stays as it was

## Why These Decisions

**An editor can change or delete any template, whoever registered it** (owner, 2026-12-23).
