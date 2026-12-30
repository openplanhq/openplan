# Changing who has access

## Purpose

Who may give, change and take away roles, on a stack and on the platform, and what openplan refuses whoever asks. This is what the server does, whatever page or program the change comes from. Making someone an admin from the server is in `backend/auth/first-admin`.

## Requirements

### Requirement: Only those who manage access change it

When someone signed in asks to change a role, on a stack or on the platform, and doesn't manage access there, the system MUST refuse. A stack's owners and openplan's admins manage access to the stack, and only admins manage access to the platform.

#### Scenario: Someone who manages a stack's access

- **WHEN** an owner of a stack, or an admin, gives, changes or takes away the role of someone who has signed in, and the stack still has an owner after it
- **THEN** it is done, another owner's role included

#### Scenario: Someone who manages the platform's access

- **WHEN** an admin gives, changes or takes away the platform role of someone who has signed in, and there is still an admin after it
- **THEN** it is done, another admin's role included

#### Scenario: Someone who doesn't manage a stack's access

- **WHEN** someone who is neither an owner of a stack nor an admin gives someone a role on it, or takes one away
- **THEN** it is refused, and nobody's role changes

#### Scenario: Someone who doesn't manage the platform's access

- **WHEN** someone who isn't an admin, such as an editor or a stack's owner, gives someone a role on the platform, or takes one away
- **THEN** it is refused, and nobody's role changes

#### Scenario: Someone who has just lost the admin role

- **WHEN** someone who has just lost the admin role gives someone a role on the platform, themselves included, or takes one away
- **THEN** it is refused, and changes nobody's role

#### Scenario: Their own role

- **WHEN** someone who doesn't manage access, on a stack or on the platform, tries to give up their own role there
- **THEN** it is refused, and they keep it

### Requirement: Keep a stack's only owner

The system MUST refuse anyone who asks to lower or take away the role of a stack's only owner.

#### Scenario: The only owner

- **WHEN** anyone, that owner and an admin included, lowers or takes away the role of a stack's only owner
- **THEN** it is refused, and they are still its owner

#### Scenario: An owner beside another

- **WHEN** an owner gives up their own role, and someone else is an owner of the stack
- **THEN** it is done

### Requirement: Keep the only admin

The system MUST refuse to lower or take away the role of the only admin. Whoever runs the server can still put someone else in their place.

#### Scenario: The only admin

- **WHEN** the only admin lowers or gives up their own role
- **THEN** it is refused, and they are still an admin

#### Scenario: Two admins who remove each other

- **WHEN** the only two admins each lower or take away the other's role
- **THEN** one of the changes is made, the other is refused, and one of them is still an admin

### Requirement: A new role replaces the old one

When someone who has a role, on a stack or on the platform, is given another one there, the new role MUST take the place of the old one.

#### Scenario: Another role on a stack

- **WHEN** someone who has a role on a stack is given another one there
- **THEN** the new role takes the place of the old one

#### Scenario: Another role on the platform

- **WHEN** someone who has a role on the platform is given another one there
- **THEN** the new role takes the place of the old one

### Requirement: Only people who have signed in

The system MUST refuse to give a role to someone who has never signed in, except to the first admins its settings name.

#### Scenario: Someone who has never signed in

- **WHEN** someone who manages access gives a role, on a stack or on the platform, to someone who has never signed in
- **THEN** it is refused, and the answer says that they have to sign in once first

### Requirement: Whoever creates a stack owns it

The system MUST make whoever creates a stack its owner.

#### Scenario: A new stack

- **WHEN** someone creates a stack
- **THEN** they are its owner

#### Scenario: The owner can't be saved

- **WHEN** someone creates a stack, and they can't be saved as its owner
- **THEN** the stack isn't created either

#### Scenario: A creator who is no longer an editor

- **WHEN** someone who created a stack, and still owns it, loses the editor role on the platform
- **THEN** they are still an owner of the stack

#### Scenario: Another owner removes the creator

- **WHEN** another owner takes away the role of the person who created the stack
- **THEN** it is done, as for any owner

### Requirement: A change that changes nothing succeeds

A change that someone may make MUST succeed when it asks for what is already so, and MUST be recorded in the audit trail like any other.

#### Scenario: The role they already have

- **WHEN** someone who manages access gives a person who has signed in the role that person already has
- **THEN** it succeeds, the role stays the same, and the change is recorded

#### Scenario: No role to take away

- **WHEN** someone who manages access takes away the role of someone who has none there
- **THEN** it succeeds, and the change is recorded

## Why These Decisions

**Only those who manage access change a role, and nobody else can even give up their own** (owner, 2026-12-23).

**Another owner can remove a stack's creator** (owner, 2026-12-23).

**The only admin keeps the role** (owner, 2026-12-26): openplan used to have a root role to fall back on when nobody was an admin, and that role is gone.
