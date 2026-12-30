# The first admin

## Purpose

How an install gets its first admin, and how whoever runs the server makes someone an admin at any time after that. How admins give roles in the app is in `backend/auth/changing-access`.

## Requirements

### Requirement: Come without an admin

A new install MUST have no admin until whoever runs the server makes one.

#### Scenario: Nobody is named

- **WHEN** openplan starts on a new install whose settings name no first admin
- **THEN** nobody is an admin, and the log says how to make someone an admin

#### Scenario: The Compose files as they come

- **WHEN** an install uses the Compose files and the example settings as they come
- **THEN** its settings name no first admin

### Requirement: Make someone an admin from the server

Whoever runs the server MUST be able to give the admin role to someone who has signed in, with the `make-admin` command, whether or not there is an admin already.

#### Scenario: Nobody is an admin yet

- **WHEN** the command is run with the ID of someone who has signed in, and nobody is an admin
- **THEN** that person is an admin

#### Scenario: Others are admins

- **WHEN** the command is run without `--only`, with the ID of someone who has signed in, and others are admins
- **THEN** that person is an admin too, the others stay admins, and the command names the new admin

#### Scenario: Someone with other roles

- **WHEN** the command is run with the ID of someone who has another role on the platform, or roles on stacks
- **THEN** admin takes the place of the role on the platform, and the roles on stacks stay as they are

#### Scenario: Someone who has never signed in

- **WHEN** the command is run with something that isn't the ID of anyone who has signed in, such as an email
- **THEN** it says so, and nobody's role changes

### Requirement: Make someone the only admin

With `--only`, the command MUST also take the admin role from everyone else.

#### Scenario: There are other admins

- **WHEN** the command is run with `--only` and the ID of someone who has signed in, and others are admins
- **THEN** that person is the only admin, and the command lists who lost the role

#### Scenario: Someone else who isn't an admin

- **WHEN** the command is run with `--only`, and someone else isn't an admin but has another role, on the platform or on a stack
- **THEN** they keep it

### Requirement: Name the first admins in the settings

When it starts, openplan MUST make admins of the people its settings name as first admins, but only if nobody is an admin.

#### Scenario: Named, and nobody is an admin

- **WHEN** openplan starts, its settings name people, and nobody is an admin
- **THEN** everyone named is an admin, whether or not they have ever signed in, and the log says who

#### Scenario: Someone is an admin already

- **WHEN** openplan starts, its settings name people, and someone is an admin
- **THEN** the setting changes nobody's role, and the log says who is named and isn't an admin

#### Scenario: Someone named who was removed

- **WHEN** someone the settings name has lost the admin role, and openplan starts again while someone else is an admin
- **THEN** they don't get it back

#### Scenario: It can't be saved

- **WHEN** the people the settings name can't be saved as admins
- **THEN** none of them is an admin, and openplan doesn't start

#### Scenario: Something that can't be an ID

- **WHEN** the setting holds something that can't be an ID, such as an email, or a comma between two IDs
- **THEN** openplan doesn't start, and says which part is wrong

### Requirement: Leave root behind

When it starts, openplan MUST take the root role, which it had up to v0.5.0, from everyone who still has it, and make nobody an admin for it.

#### Scenario: The setting that named root

- **WHEN** the api is started with the setting that used to name root
- **THEN** it doesn't start, it changes nothing, and it says what to do instead

#### Scenario: People who were root

- **WHEN** the api starts on an install where people still have the root role
- **THEN** none of them has it any more, nobody becomes an admin for having had it, those who were admins as well still are, and the server's log names everyone who had it

## Why These Decisions

**No install comes with an admin** (owner, 2026-12-26): the first one is always made on purpose.

**A command on the server makes an admin, or the only admin** (owner, 2026-12-26): it makes the first one, and gets people back in when no admin can.

**The setting that names first admins is for automation** (owner, 2026-12-26): a preview, for example, has nobody to run the command.

**Root is gone, and nobody who was root becomes an admin for it** (owner, 2026-12-26): root and admin could do the same things, so there were two names for one role.
