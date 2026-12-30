# Access

## Purpose

Show who holds a role on a stack, or on the platform, and let those who manage access change it. A stack's page is `/stacks/<id>/access`, open to its owners and platform admins. The platform's is `/access`, open to platform admins.

## Requirements

### Requirement: List who was given a role here

A stack's page MUST list everyone given a role on that stack, and the platform's everyone given a role on the platform, each with that role.

#### Scenario: On a stack

- **WHEN** you open a stack's Access
- **THEN** it lists those given a role on that stack, each with their role

#### Scenario: On the platform

- **WHEN** you open the platform's Access
- **THEN** it lists those given a role on the platform, each with their role

#### Scenario: The order of the list

- **WHEN** the people are listed
- **THEN** they are in order of role, highest first, then of name: owner, approver, operator, viewer on a stack, and admin, editor, viewer on the platform

#### Scenario: Someone whose role you just changed

- **WHEN** you change someone's role
- **THEN** they keep their place in the list until you come back to the page

#### Scenario: More than ten people

- **WHEN** more than ten people are listed
- **THEN** there is a filter, which leaves only those whose name or email contains what you type

#### Scenario: Nobody the filter matches

- **WHEN** nobody listed matches the filter
- **THEN** the page says so

#### Scenario: A stack nobody has a role on

- **WHEN** nobody was given a role on the stack
- **THEN** the page says that no one has access to it yet

### Requirement: Tell people apart

The page MUST say which person is you, and show the email of each person where openplan knows it.

#### Scenario: Which one is you

- **WHEN** you are in the list, or among the people a search finds
- **THEN** "(you)" follows your name

#### Scenario: Someone whose email is known

- **WHEN** a person is in the list, or found by a search, and openplan knows their email
- **THEN** it is under their name

#### Scenario: Someone openplan has no record of

- **WHEN** someone was given a role, and openplan has no record of them
- **THEN** they are listed as "Unknown person" with their ID, after everyone else with that role

### Requirement: Say what a role is for

Where you choose a role, the page MUST list the roles from the highest to the lowest, and say what a stack's owner, approver and viewer may do, and what each role on the platform may do.

#### Scenario: A role on a stack

- **WHEN** you open the list of roles to choose from, on a stack
- **THEN** the page says that an owner manages who has access and does what an approver does, that an approver approves plans and does what an operator does, and that a viewer sees the stack, its runs and their logs, and every template

#### Scenario: A role on the platform

- **WHEN** you open the list of roles to choose from, on the platform
- **THEN** the page says that an admin manages access to the platform and to every stack and does what an editor does, that an editor creates stacks, publishes templates and sees what a viewer sees, and that a viewer sees every stack and template

### Requirement: Let you give, change and take away a role

The page MUST let you give someone a role, change it and take it away without leaving the list. When it can't, it MUST say why.

#### Scenario: Finding someone

- **WHEN** you type two letters or more of someone's name or email
- **THEN** up to six of the people who have signed in and match are offered, and the page says when there are more

#### Scenario: One letter

- **WHEN** you have typed a single letter
- **THEN** nobody is offered yet

#### Scenario: Someone who has a role already

- **WHEN** a search finds someone who already has a role here
- **THEN** they show with that role, and can't be picked

#### Scenario: Giving someone a role

- **WHEN** you pick someone and choose Grant access
- **THEN** they are given the role shown beside them, which is viewer, the lowest, until you choose another, and join the list

#### Scenario: The next person

- **WHEN** you have given someone a role, or cleared the person you picked
- **THEN** the role for the next person is viewer again, until you choose another

#### Scenario: Nobody is picked

- **WHEN** you haven't picked anyone
- **THEN** Grant access can't be pressed

#### Scenario: Giving someone a role is refused

- **WHEN** openplan refuses to give someone the role
- **THEN** the page says why, and the person and the role stay picked, so you can try again

#### Scenario: Changing someone's role

- **WHEN** you choose another role on someone's row
- **THEN** they have that role instead of the one they had

#### Scenario: Taking someone's role away

- **WHEN** you remove someone
- **THEN** they leave the list

#### Scenario: A change that is refused

- **WHEN** openplan refuses to change someone's role, or to take it away
- **THEN** their row says why, and shows the role they still have

#### Scenario: Giving up managing access

- **WHEN** you lower or take away your own role on the platform, or lower your own on a stack, and may no longer manage access there
- **THEN** the page at once says "Not permitted" in place of the list

#### Scenario: Taking away your only way in

- **WHEN** you take away your own role on a stack, and nothing else lets you see the stack
- **THEN** the page turns into "Page not found"

### Requirement: Say why someone can't be found

When a search finds nobody, the page MUST say what brings a person into it.

#### Scenario: Nobody found

- **WHEN** you have typed two letters or more, and nobody matches
- **THEN** the page says so, that people appear once they have signed in to openplan, and to ask them to sign in and then search again

### Requirement: Keep the only owner and the only admin

The page MUST NOT offer to change or take away the role of a stack's only owner or of the platform's only admin.

#### Scenario: The only owner or the only admin

- **WHEN** a stack has one owner, or the platform has one admin
- **THEN** that person's role can't be changed, and they can't be removed

#### Scenario: More than one owner or admin

- **WHEN** there is another owner on the stack, or another admin on the platform
- **THEN** any of them can be removed

#### Scenario: Down to the last one

- **WHEN** you remove an owner or an admin, and one is left
- **THEN** the one who is left can no longer be removed

#### Scenario: Someone else was quicker

- **WHEN** you change or take away the role of an owner or an admin, and meanwhile someone else has left them the only one
- **THEN** openplan refuses, their row says to make someone else an owner or an admin first, and the list is brought up to date

## Why These Decisions

**The role goes back to viewer after each person** (owner, 2026-12-30): a role chosen for one person must not reach the next by accident.

**"(you)" follows your own name** (owner, 2026-10-19): it is how other products mark you in a list of people something is shared with.

**The only owner's role is locked without saying why** (owner, 2026-10-19), and so is the only admin's, since openplan always keeps an admin (owner, 2026-12-26).
