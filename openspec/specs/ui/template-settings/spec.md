# Template settings

## Purpose

Hold the two actions that change what is installed: moving a template to another revision, and destroying it. It is an installed template's Settings tab, `/stacks/<id>/templates/<id>/settings`. Anyone who can see the stack can open it, and only someone who may operate the stack can act there.

## Requirements

### Requirement: Say which revision is installed

The page MUST say which revision the template is set to, and which folder of its repository its code is in.

#### Scenario: The installed revision

- **WHEN** Settings has loaded, and the template's code is in a folder of its repository
- **THEN** it names the branch or tag, the commit and the folder of the revision the template is set to

#### Scenario: Code at the top of its repository

- **WHEN** Settings has loaded, and the template's code is at the top of its repository, not in a folder
- **THEN** the page names the repository in place of the folder

#### Scenario: The revision can't be loaded

- **WHEN** the revision's details can't be loaded
- **THEN** the page still names the branch or tag

### Requirement: Lead to another revision

The page MUST lead to Change revision when the revision can be changed.

#### Scenario: Nothing stands in the way

- **WHEN** you may operate the stack, the template isn't being destroyed or left half destroyed, and no run of it is going or waits for approval
- **THEN** Change revision leads to where you pick the new one

### Requirement: Keep destroying away from everyday work

Destroy MUST be on Settings, and not among the template's Plan and Apply.

#### Scenario: On Runs

- **WHEN** you are on the template's Runs
- **THEN** there is no Destroy beside Plan and Apply

### Requirement: Destroy only what someone approved

Destroy MUST start as a plan, so that nothing in the cloud is removed until someone approves it.

#### Scenario: What Destroy says it does

- **WHEN** you open Settings
- **THEN** it says that Destroy only plans the removal of everything the template manages, that nothing is removed until that plan is approved, and that a destroy can't be undone once it is approved

#### Scenario: Pressing Destroy

- **WHEN** you press Destroy, and stay on Settings until its plan is started
- **THEN** nothing but the plan is started, and you are on the template's Runs

#### Scenario: A destroy with something to remove

- **WHEN** the plan of a destroy finds something to remove
- **THEN** it waits for someone to approve it, and nothing is removed until then

#### Scenario: Approving a destroy before its plan

- **WHEN** someone tries to have a destroy approved in advance, as an apply can be
- **THEN** it is refused, and no destroy starts

#### Scenario: A destroy with nothing to remove

- **WHEN** the plan of a destroy finds nothing to remove
- **THEN** the template counts as destroyed at once, with nothing to approve

#### Scenario: Destroy is refused

- **WHEN** the destroy can't be started
- **THEN** the page says why, and you stay on Settings

#### Scenario: A destroy that stopped partway

- **WHEN** you may operate the stack, Settings has loaded, the template's destroy stopped partway, and no run of it is going or waits for approval
- **THEN** Destroy can be pressed again, and the revision can't be changed

### Requirement: Say why an action is locked

When Change revision or Destroy can't be used, the page MUST say why, beside it.

#### Scenario: Someone who may only look

- **WHEN** you can see the stack but not operate it
- **THEN** both are locked, and each says that it needs operator access

#### Scenario: A run is going

- **WHEN** you may operate the stack, Settings has loaded, the template isn't being destroyed or left half destroyed, and a run of it is going, a destroy's plan included
- **THEN** both are locked, and each says which run to wait for

#### Scenario: A plan waits

- **WHEN** you may operate the stack, Settings has loaded, the template isn't left half destroyed, and a plan of it waits for approval, a destroy's included
- **THEN** both are locked, and each says which run to apply or discard first

#### Scenario: A failed destroy, about to be tried again

- **WHEN** you may operate the stack, Settings has loaded, the template's destroy stopped partway, and a new one is being planned or waits for approval
- **THEN** both are locked: Destroy says which run to wait for, or to apply or discard first, and Change revision says that the template's destroy failed

#### Scenario: A destroy is under way

- **WHEN** you may operate the stack, and you open Settings while what the template made is being destroyed
- **THEN** both are locked, and each says that a destroy is in progress

#### Scenario: The runs are still loading

- **WHEN** you may operate the stack, the template isn't being destroyed, and its runs are still loading
- **THEN** Destroy is locked, and says that they are loading

#### Scenario: The runs can't be loaded

- **WHEN** you may operate the stack, the template isn't being destroyed, and its runs can't be loaded
- **THEN** Destroy is locked, and says that they couldn't be loaded
