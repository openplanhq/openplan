# Handling secrets and variables

## Purpose

What openplan does with the secrets and variables in the Environment of a stack, or of a template on it: what it shows of them, which ones a run gets, and what a run shows. A secret is a value to keep hidden, and a variable is one that can be read back. Who may see, add and delete them is in `backend/auth/roles`. The variables that a template's own code asks for are something else: who sees those is in `backend/auth/visibility`.

## Requirements

### Requirement: Never give back a saved secret

The system MUST NOT give a secret's value back to anyone who adds it, or who lists the Environment it is in.

#### Scenario: A secret

- **WHEN** an owner of the stack, or a platform admin, adds a secret, or lists what is in the stack's Environment or in a template's
- **THEN** they get the secret's name, and not its value

#### Scenario: A variable

- **WHEN** an owner of the stack, or a platform admin, adds a variable, or lists what is in the stack's Environment or in a template's
- **THEN** they get the variable's name and its value

#### Scenario: Nobody says which it is

- **WHEN** a value is added without saying whether it is a secret
- **THEN** it is kept as a secret

### Requirement: Save nothing it can't encrypt

The system MUST refuse to save a secret or a variable when it has no key to encrypt it with.

#### Scenario: No encryption key

- **WHEN** someone adds a secret or a variable, and the api was started without the key that encrypts them
- **THEN** it is refused, and nothing is saved

### Requirement: Give a run what its stack and its template have

A run MUST get the secrets and variables of its stack and those of its template. Where both set the same name, or both set the AWS role a run signs in with, the template's MUST count.

#### Scenario: From the stack

- **WHEN** a stack has a secret or a variable, nothing of a template's on that stack sets the same name, and it isn't an AWS role that the template's own takes the place of
- **THEN** the template's runs get it

#### Scenario: From the template

- **WHEN** a template on a stack has a secret or a variable of its own
- **THEN** its runs get it

#### Scenario: The same name in both

- **WHEN** a stack, and a template on it, each have a secret or a variable of the same name
- **THEN** the template's runs get the template's value, and it is a secret only if the template's is one

#### Scenario: An AWS role of the template's own

- **WHEN** a template sets one AWS role for both plans and applies, and its stack sets one for plans alone, for applies alone, or one for each
- **THEN** the template's runs get the template's, and not the stack's

#### Scenario: Someone else's

- **WHEN** another template on the same stack, or another stack, has a secret or a variable
- **THEN** the run isn't given it

### Requirement: Hide a run's secrets in what it shows

In what a step of a run prints, and in the texts and numbers of the resources it plans to change, the system MUST hide the value of every secret that step was given. A run goes in steps, such as planning and applying.

#### Scenario: In its log

- **WHEN** a step of a run prints the value of a secret it was given
- **THEN** the run's log shows `******` there, while the run goes and once it is over

#### Scenario: In the reason it failed

- **WHEN** a run fails with an error that one of its steps printed, and the value of a secret that step was given is in it
- **THEN** the reason the run gives shows `******` there

#### Scenario: In its planned changes

- **WHEN** a step of a run plans to change a resource, and the value of a secret it was given is in one of the resource's texts or numbers
- **THEN** the list of planned changes doesn't show that value there

#### Scenario: A variable in its log

- **WHEN** a run prints a variable's value, and no secret's value is in it
- **THEN** its log shows the variable's value

### Requirement: Name a wrong AWS switch, and not what it holds

When the entry that turns signing in to AWS on or off fails a run, because it is neither true nor false, the reason the run gives MUST name the entry, and MUST NOT show what it holds.

#### Scenario: A switch that is neither true nor false

- **WHEN** the entry a run gets that turns signing in to AWS on or off is neither true nor false
- **THEN** the run fails, and the reason names the entry and not what it holds

### Requirement: Close a live log to someone who may no longer see it

The system MUST close a run's live log to someone who is following it and may no longer see it.

#### Scenario: Their access ends

- **WHEN** someone who is following a run's log loses the only role that lets them see its stack
- **THEN** openplan closes the log by itself

#### Scenario: Their session ends

- **WHEN** someone who is following a run's log logs out in another tab, or their session ends
- **THEN** openplan closes the log by itself

#### Scenario: It can't be checked

- **WHEN** openplan can't find out whether someone who is following a run's log is still signed in
- **THEN** it closes the log, rather than go on

#### Scenario: They may still see it

- **WHEN** someone who is following a run's log is still signed in and may still see its stack, and the step the log comes from is still going
- **THEN** the log goes on

## Why These Decisions

**A variable can be read back** (owner, 2026-10-23): people need to check later what a stack runs with, such as its region, without deleting it and adding it again.

**A run's log shows variables too** (owner, 2026-10-23): openplan hides only secrets there.
