# What people can see

## Purpose

What openplan shows to whom, and what it says about things a person can't see: the server's answers, whatever page they are on. Which role allows what is in `backend/auth/roles`.

## Requirements

### Requirement: Don't say that a hidden stack exists

The system MUST answer someone who can't see a stack as if it didn't exist, whether they look at it or try to change it.

#### Scenario: A stack they can't see

- **WHEN** someone asks for a stack they can't see, or for anything on it, or tries to change it
- **THEN** they get the answer they would get if it didn't exist

#### Scenario: A stack they can see

- **WHEN** someone can see a stack, and tries something their role doesn't allow
- **THEN** they are told that it isn't permitted

### Requirement: An ID gives no access

The system MUST go by what a person's roles allow on the stack that something is on, not by whether they know its ID.

#### Scenario: The ID of something on another stack

- **WHEN** someone uses the ID of a run, or of a template on a stack, and can't see that stack
- **THEN** they get the answer they would get if it didn't exist

#### Scenario: Through a run or a stack they can see

- **WHEN** someone asks for another run's log through a run they can see, or tries to delete another stack's secret through a stack they own
- **THEN** they get the answer they would get if it didn't exist, and nothing is deleted

### Requirement: Leave out of a list what the person can't see

The lists of stacks and of what needs attention MUST hold only what is on stacks the person can see, and the list of queued work only what that person asked for.

#### Scenario: Stacks, and what needs attention

- **WHEN** someone lists the stacks, or what needs attention
- **THEN** only what is on stacks they can see is there, and nothing says that anything was left out

#### Scenario: The next page and a search

- **WHEN** someone goes to the next page of the stacks, or searches them
- **THEN** a stack they can't see is left out there too

#### Scenario: A stack that can't be checked

- **WHEN** openplan can't find out whether the person can see one of the stacks
- **THEN** the whole list fails, rather than come without that stack

#### Scenario: What someone asked openplan to do

- **WHEN** someone lists the work openplan has queued
- **THEN** only what they asked for themselves is there

### Requirement: Open every template to everyone with a role

The system MUST let everyone who has a role, on the platform or on any stack, read every template, and nobody else. For people whose only role is on a stack that was created by a version from before this rule, it begins the next time openplan starts.

#### Scenario: A role on one stack

- **WHEN** someone's only role is on one stack, whichever role it is
- **THEN** they can read every template: its repository, its revisions with their commits, and its variables

#### Scenario: No role

- **WHEN** someone with no role asks for a template, or for the list of them
- **THEN** they are told that it isn't permitted, in the same words whether or not there is such a template

#### Scenario: Their last role goes

- **WHEN** someone's last role is taken away, or goes with the stack it was on
- **THEN** they can't read templates any more

#### Scenario: One of two roles goes

- **WHEN** someone loses a role on one stack, and has one on another
- **THEN** they can still read every template

#### Scenario: A stack from an older version

- **WHEN** openplan starts, and has a stack from a version that didn't let its people read templates
- **THEN** its people can read them from then on

### Requirement: Let those who give roles find people

The system MUST let a platform admin, and an owner of a stack, search everyone who has signed in, by part of their name or email.

#### Scenario: Someone with no role yet

- **WHEN** a platform admin, or an owner on their stack, searches for someone who has signed in and has no role
- **THEN** they find them, with their name and email

### Requirement: Show a template's variables to everyone on its stack

The system MUST show the values given to a template's variables on a stack to everyone who can see that stack, and MUST refuse one for a variable marked sensitive. The secrets and variables in the Environment aren't among them: who may list those is in `backend/auth/roles`.

#### Scenario: A variable's value

- **WHEN** a viewer opens a stack
- **THEN** they see the values given to its templates' variables, and none of the secrets and variables in the Environment

#### Scenario: A value for a sensitive variable

- **WHEN** someone adds a template to a stack, changes its variables or changes its revision, and gives a value for a variable that is marked sensitive in the revision the value is for
- **THEN** it is refused, and that value isn't stored

#### Scenario: A variable that becomes sensitive

- **WHEN** a template on a stack moves to a revision that marks a variable sensitive, and that variable had a value
- **THEN** the value isn't carried over

### Requirement: Say which version runs only to people who are signed in

The server MUST tell its version to anyone who is signed in, and to nobody else.

#### Scenario: Someone who is signed in

- **WHEN** someone who is signed in asks for the version, even with no role
- **THEN** they are told exactly which one runs

#### Scenario: Nobody is signed in

- **WHEN** a request comes without a session
- **THEN** no answer to it says which version runs

### Requirement: Keep tenants apart

The system MUST answer about another tenant's stacks, templates, runs, logs, secrets and AWS connections as if they didn't exist, to admins too. A tenant is one organisation's stacks and templates, with everything on them. Every install has one tenant today.

#### Scenario: Something of another tenant's

- **WHEN** someone uses the ID of something of another tenant's, to see it or to change it, even as a platform admin
- **THEN** they get the answer they would get if it didn't exist, and it stays as it was

#### Scenario: A list

- **WHEN** someone lists stacks, templates, revisions, runs, logs or secrets
- **THEN** none of another tenant's are in the list

## Why These Decisions

**Anyone with a role can read every template, and only platform editors and admins can change one** (owner, 2026-12-23): to add a template to a stack, or to change its variables or its revision there, people need to see what is in it. Before this, someone whose only role was on a stack couldn't.
