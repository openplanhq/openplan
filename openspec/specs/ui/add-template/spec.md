# Add template

## Purpose

Put one registered template on a stack, with the values it needs, ready to plan. The page is `/stacks/<id>/templates/new`, open to anyone who may operate the stack. How the box of a variable works, and which values are refused, is in the spec for Variables.

## Requirements

### Requirement: Find one template among hundreds

The search MUST find a template by its name, its repository or its folder, offer the best matches first, and say where each one's code is.

#### Scenario: Before you type

- **WHEN** you open the search and have typed nothing
- **THEN** it offers up to six templates, in alphabetical order, and says how many there are

#### Scenario: What you type

- **WHEN** you type one word or more
- **THEN** only the templates that match every word, in their name, repository or folder, are offered

#### Scenario: A few letters of a name

- **WHEN** you type a name's first letter and then others of it, in order and close together, such as ekc for eks-cluster
- **THEN** that template is among the matches

#### Scenario: The best match

- **WHEN** one template's name starts with what you type, and another has it only in its repository or folder
- **THEN** the first is offered above the second

#### Scenario: Two names that start with it

- **WHEN** the names of two templates start with what you type, and one name is shorter
- **THEN** the shorter one is offered first

#### Scenario: The start of a word

- **WHEN** what you type is at the same place in two names of the same length, and starts a word in only one of them
- **THEN** that one is offered first

#### Scenario: More matches than it shows

- **WHEN** more than six templates match
- **THEN** the six best are offered, and the search says how many match

#### Scenario: Two templates of the same name

- **WHEN** templates are offered, and two of them have the same name
- **THEN** under each name are its repository, its folder if it has one that isn't the name itself, and the branch or tag it follows

#### Scenario: No match

- **WHEN** no template matches
- **THEN** the search says so, and offers Register template if you may register one

#### Scenario: A template that never synced

- **WHEN** no sync of a registered template has succeeded yet
- **THEN** it isn't offered

### Requirement: Start from the template's latest revision

The page MUST pick the template's latest revision for you, and MUST leave any other, such as another branch's, for you to pick.

#### Scenario: The latest revision

- **WHEN** you pick a template you hadn't picked yet, and its revisions have loaded
- **THEN** the latest is picked for you and marked latest, even when another branch has a newer one

#### Scenario: Another revision

- **WHEN** you open the list of revisions
- **THEN** every commit synced into the template is there, whatever its branch, newest first by when it was first synced, and you can pick any

#### Scenario: Telling the revisions apart

- **WHEN** you open the list of revisions
- **THEN** each has the branch or tag it came from, its commit, and when it was first synced

#### Scenario: The revisions can't be loaded

- **WHEN** the revisions of the template you picked can't be loaded
- **THEN** the page says so and offers Retry, which loads them again

### Requirement: Ask for every value the revision needs

The page MUST ask for every value the picked revision takes, and MUST say where the sensitive ones go instead.

#### Scenario: What it asks for

- **WHEN** a revision is picked, and its variables have loaded
- **THEN** there is a box for each of its variables that isn't sensitive, and for no other

#### Scenario: A sensitive value you may set

- **WHEN** the revision takes a sensitive value, and you manage the stack's access
- **THEN** the page names the secret to add to the template's Environment once the template is added, without a link that would take you off the form

#### Scenario: A sensitive value an owner sets

- **WHEN** the revision takes a sensitive value, and you don't manage the stack's access
- **THEN** the page names the secret, and says that an owner adds it once the template is added

#### Scenario: A revision that takes nothing

- **WHEN** the revision takes no variables
- **THEN** the page says so

#### Scenario: The variables can't be loaded

- **WHEN** the revision's variables can't be loaded
- **THEN** the page says so, rather than that there are none, and the template can't be added

### Requirement: Keep what you typed while you look at other templates

Opening the search again MUST NOT cost you what you picked and typed. Picking another template MUST start with empty boxes.

#### Scenario: The same template again

- **WHEN** you choose Change after picking a revision or typing values, and pick the same template
- **THEN** the revision you picked and the values you typed are still there

#### Scenario: Another template

- **WHEN** you choose Change after typing values, and pick another template
- **THEN** its boxes are empty, even for a variable of the same name

### Requirement: Let you leave without adding it

The page MUST let you go back to the stack without adding anything.

#### Scenario: Choosing Cancel

- **WHEN** you choose Cancel before you add the template
- **THEN** you are on the stack's page, and nothing was added

### Requirement: Change nothing in the cloud

Adding a template MUST start no run, and MUST leave you where the first one is started.

#### Scenario: Once it is added

- **WHEN** you stay on the page until the template is added
- **THEN** you are on the template's Runs, and no run was started

#### Scenario: You left before it was added

- **WHEN** you leave the page while the template is being added
- **THEN** you stay where you went

### Requirement: Say who can register the first template

When no template is registered, the page MUST say what to do, or who can do it.

#### Scenario: Someone who may register templates

- **WHEN** no template is registered, and you may register one
- **THEN** the page offers Register template

#### Scenario: Someone who may not register templates

- **WHEN** no template is registered, and you may not register one
- **THEN** the page says that templates appear once someone who can publish registers one

## Why These Decisions

**Another branch's revision is never picked for you** (owner, 2026-11-30): a template holds the commits of every branch synced into it, and a feature branch's newer commit must never be the default. You can still pick one on purpose, and the branch beside each revision is the guard against a wrong pick.
