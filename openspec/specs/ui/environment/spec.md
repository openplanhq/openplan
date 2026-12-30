# Environment

## Purpose

Hold the secrets and variables runs get: a stack's go to every template on it, and a template's own to that template alone. Each Environment has two tabs: Secrets, for values to keep hidden, and Variables, for values that can be read back. A stack's Environment is at `/stacks/<id>/environment`. A template's is the Environment tab of an installed template, `/stacks/<id>/templates/<id>/environment`. Both are open to those who manage the stack's access: its owners and platform admins. Which entries a run gets, and what it shows of them, is in [Handling secrets and variables](../../backend/environment/handling/spec.md).

## Requirements

### Requirement: Say whose runs get these entries

A stack's Environment MUST say whose runs get its entries, and which wins when a template has one of the same name. A template's MUST say what its runs use while it has none of its own.

#### Scenario: A stack's Environment

- **WHEN** you open a stack's Environment
- **THEN** it says that every template in the stack runs with these, and that a template's own entry overrides one of the same name

#### Scenario: A template with no secrets, or no variables

- **WHEN** you open a template's Environment, and it has no secrets of its own, or no variables
- **THEN** the Secrets tab, or the Variables tab, says that the template's runs use the stack's

#### Scenario: Adding to a template

- **WHEN** you add an entry in a template's Environment
- **THEN** it is that template's own, and isn't among the stack's

#### Scenario: A stack with nothing added

- **WHEN** a stack has no secrets, or no variables
- **THEN** the Secrets tab, or the Variables tab, says so, and that what you add there is for every template in the stack

### Requirement: Never show a saved secret

The page MUST NOT show a secret's value once it is saved.

#### Scenario: A saved secret

- **WHEN** a secret is listed
- **THEN** its name is there, and when it was added, and never its value

### Requirement: Make the safe choice the easy one

The page MUST open on Secrets, and hide a secret while you type it.

#### Scenario: Opening the page

- **WHEN** you open an Environment
- **THEN** its Secrets show, and not its Variables

#### Scenario: Which of the two you add

- **WHEN** you add an entry
- **THEN** it is a secret if you add it under Secrets, and a variable if you add it under Variables

#### Scenario: Typing a secret

- **WHEN** you type a secret's value
- **THEN** what you type is hidden

#### Scenario: Checking what you typed

- **WHEN** you choose Show value on a secret you are typing
- **THEN** what you typed shows, and the next secret you type starts hidden again

#### Scenario: Leaving a secret half typed

- **WHEN** you go to Variables with a secret half typed
- **THEN** its value isn't in the form there, and the secret is as you left it when you come back to Secrets

### Requirement: Show a variable whole

The page MUST let you read a variable's whole value.

#### Scenario: A variable

- **WHEN** the variables are listed
- **THEN** each shows its name and its value

#### Scenario: A long value

- **WHEN** a variable's value takes more than three lines
- **THEN** Show all is offered and opens it, and Show less closes it again

#### Scenario: A value that fits

- **WHEN** a variable's value takes three lines or fewer
- **THEN** there is no Show all

### Requirement: Let you add and remove entries

The page MUST let you add an entry by its name and value, and remove one. It MUST NOT change the value you type, and when it can't add or remove an entry it MUST say why.

#### Scenario: The order of the list

- **WHEN** the secrets or the variables are listed
- **THEN** they are in the order they were added, the newest last

#### Scenario: Adding an entry

- **WHEN** you add an entry
- **THEN** it joins the list, and leaves the form

#### Scenario: Something left out

- **WHEN** you add an entry without a name or without a value
- **THEN** the page says that both are required, and nothing is saved

#### Scenario: Spaces and line breaks in a value

- **WHEN** you add a value with spaces at its ends, or with line breaks
- **THEN** the page keeps them, exactly as you typed them

#### Scenario: Spaces around the name

- **WHEN** the name you type has spaces around it
- **THEN** they are dropped

#### Scenario: A line break at the end of one line

- **WHEN** a value is one line that ends with a line break, as one copied from a file may
- **THEN** the page says that the line break is saved as part of the value

#### Scenario: Enter in a value of one line

- **WHEN** you typed a name and a value with no line break in it, and press Enter in the value
- **THEN** the entry is added

#### Scenario: Shift and Enter

- **WHEN** you hold Shift and press Enter in a value of one line
- **THEN** it is a line break in the value, so you can type a second line

#### Scenario: Enter in a value of several lines

- **WHEN** you press Enter in a value that already has a line break
- **THEN** it is one more line break in the value

#### Scenario: A name that is taken

- **WHEN** you add an entry to an Environment under a name it already has
- **THEN** nothing is saved, and the page marks the name and says that it is taken

#### Scenario: A name openplan doesn't take

- **WHEN** the name isn't one an environment variable can have, or is one that openplan keeps for itself, such as PATH
- **THEN** nothing is saved, and the page marks the name and says why

#### Scenario: Deleting an entry

- **WHEN** you delete an entry
- **THEN** it leaves the list

#### Scenario: A delete that fails

- **WHEN** an entry can't be deleted
- **THEN** it stays in the list, and the page says why

### Requirement: Say what AWS needs to trust a template's runs

Where openplan has an issuer, the address AWS checks its runs against, a template's Environment MUST show what an AWS trust policy has to name for that template's runs, and which entry replaces the audience.

#### Scenario: What a trust policy names

- **WHEN** you open a template's Environment, it loads, and openplan has an issuer
- **THEN** it shows the issuer, AWS's usual audience, which entry here or on the stack replaces that audience, and the subject of the template's plans and that of its applies, each whole and, where the browser lets a page copy, with a button to copy it

#### Scenario: What makes runs use it

- **WHEN** you open a template's Environment, it loads, and openplan has an issuer
- **THEN** it names the entries that make this template's runs sign in to AWS and say with which role, whether they are set here or on the stack

#### Scenario: An openplan with no issuer

- **WHEN** openplan has no issuer
- **THEN** none of this is on the page

## Why These Decisions

**The Secrets and Variables tabs carry no counts** (owner, 2026-10-23): numbers stay out of tabs and section headers.

**A template's Environment that has entries says nothing of the stack's** (owner, 2026-11-02).

**A variable's value is never cut for good** (owner, 2026-12-05): so an ARN or an address reads whole and can be selected. It stops at three lines until you ask, because a certificate shown whole would bury the other entries and push the form off the screen.
