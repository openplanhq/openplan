# Register template

## Purpose

Turn a Terraform or OpenTofu module in a GitHub repository into a template that stacks can add. The page is `/templates/new`, open to platform editors and admins.

## Requirements

### Requirement: Ask where the module is

The page MUST ask for the repository's owner and name, the branch or tag, and the folder the module is in, and register what you typed.

#### Scenario: What it starts from

- **WHEN** you open the page
- **THEN** the owner is hashicorp, the branch or tag is main and the folder is the top of the repository, and the repository's name is left for you to type

#### Scenario: What you typed

- **WHEN** you press Register template
- **THEN** what is registered is the owner, repository, branch or tag and folder as you typed them

### Requirement: Say what openplan does with the module

The page MUST say what openplan does with the module before you register it, and, while you wait, which one it is registering and what it is doing.

#### Scenario: Before you register

- **WHEN** you open the page
- **THEN** it says that openplan clones the repository, reads the module's variables and its template.yaml, and registers the commit the branch or tag points at

#### Scenario: What happens to new commits

- **WHEN** you are asked for the branch or tag
- **THEN** the page says that a branch's new commits sync by themselves unless automatic sync is off, and that Sync picks them up at once

#### Scenario: While it registers

- **WHEN** the module is being registered
- **THEN** the page names the repository, the branch or tag, and the folder if it is in one, and nothing in the form can be changed

#### Scenario: What it is doing

- **WHEN** the module is being registered
- **THEN** the page says that openplan is cloning the repository and reading the module, and that the template opens here once it is registered

### Requirement: Let you leave without registering it

The page MUST let you go back to Templates without registering anything.

#### Scenario: Choosing Cancel

- **WHEN** you choose Cancel before you register the module
- **THEN** you are on Templates, and nothing was registered

### Requirement: Open the template once it is registered

The page MUST take you to the template once it is registered, and only if you waited for it.

#### Scenario: Once it is registered

- **WHEN** you stay on the page until the module is registered
- **THEN** the template's page opens in place of the form, so Back doesn't lead to the form again

#### Scenario: You left before it was registered

- **WHEN** you leave the page while the module is being registered
- **THEN** you stay where you went, and the registration goes on

### Requirement: Keep one template for each module

Registering a repository and folder that are a template already, with the owner and the repository in the same capitals, MUST NOT make a second template.

#### Scenario: The same module again

- **WHEN** you register the repository and folder of a template again, in the same capitals, with the branch or tag it follows
- **THEN** that template is synced again, and its page opens once that succeeds

#### Scenario: Another branch or tag of it

- **WHEN** you register the repository and folder of a template that stacks can add already, in the same capitals, with another branch or tag
- **THEN** that branch or tag is synced into the same template, which goes on following the one it followed

### Requirement: Say what went wrong, and what to do

When a module can't be registered, the page MUST say why, unless the registration stalled, and what to do next.

#### Scenario: No such branch or tag

- **WHEN** the repository has no branch or tag by the name you typed
- **THEN** the page says so, and says to check it, or to push it to GitHub first

#### Scenario: A repository GitHub won't show

- **WHEN** GitHub won't show openplan the repository
- **THEN** the page says that openplan can't find it, and says to check the owner and the repository and, if it is private, to ask a GitHub organization admin to install the openplan GitHub App on it

#### Scenario: No such folder

- **WHEN** the repository has no such folder at that branch or tag
- **THEN** the page says so, and says to check the folder you typed, which the form calls the root path

#### Scenario: An error in the module

- **WHEN** the module's code can't be read, for example because of a mistake in one of its files
- **THEN** the page says so, gives the error under Show details, and says to fix it and register the module again

#### Scenario: Any other reason

- **WHEN** openplan refuses to register the module, or registering it fails for any other reason
- **THEN** the page gives that reason, and says to check the fields and register it again

#### Scenario: A registration that stalled

- **WHEN** the registration hasn't ended 30 minutes after you pressed Register template
- **THEN** the page says that it failed, without a reason, and says to check the fields and register it again

#### Scenario: openplan loses track of it

- **WHEN** openplan has begun the registration, and the page can't find out how it went
- **THEN** it says that the registration may still finish, and to reload the page before you register the module again

### Requirement: Leave nothing half-registered

When registering a new module fails while you wait, the page MUST remove the template that was begun for it, and keep what you typed.

#### Scenario: A new module that failed

- **WHEN** registering a new module fails, and you waited on the page
- **THEN** its template is removed again, what you typed is still there, and you can register it again

#### Scenario: A template that can't be removed

- **WHEN** registering a new module fails, and so does removing its template
- **THEN** the page still says why the module couldn't be registered

#### Scenario: A template that stacks can add already

- **WHEN** you register the repository and folder of a template that stacks can add already, and that fails
- **THEN** that template isn't removed
