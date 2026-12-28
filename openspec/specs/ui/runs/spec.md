# Runs

## Purpose

Start a run of one template installed on a stack, say what waits on a person, and keep every run there has been. It is an installed template's Runs tab, `/stacks/<id>/templates/<id>/runs`, and what the stack's own page shows for the template it opens on. Anyone who can see the stack can open it, and only someone who may operate the stack can start a run.

## Requirements

### Requirement: Let an operator plan or apply

The page MUST let someone who may operate the stack plan the template or apply it, and MUST show the run they started, or say why there is none.

#### Scenario: Plan

- **WHEN** you press Plan
- **THEN** a run starts that shows what would change, and is never applied

#### Scenario: Apply

- **WHEN** you press Apply without Auto apply, and the run's plan finds something to change
- **THEN** the run waits for someone to approve that plan, and nothing is changed until then

#### Scenario: An apply with nothing to change

- **WHEN** you press Apply without Auto apply, and the run's plan finds nothing to change
- **THEN** the run ends there, with nothing to approve

#### Scenario: The run you started

- **WHEN** a run you asked for starts
- **THEN** it is in the list, and you are still on Runs

#### Scenario: Someone else was first

- **WHEN** you press Plan or Apply, and someone else's run has started since the page last looked
- **THEN** yours doesn't start, and the page says which run is in the way

#### Scenario: A run that can't be started

- **WHEN** openplan refuses to start your run
- **THEN** the page says why

### Requirement: Never apply without an approval

An apply MUST wait for someone's approval, unless someone who could give it chose Auto apply for that run.

#### Scenario: Auto apply

- **WHEN** you may approve the stack's plans, tick Auto apply and press Apply
- **THEN** what the run plans is applied, with nobody asked to approve it

#### Scenario: Someone who may not approve

- **WHEN** you may operate the stack but not approve its plans
- **THEN** Auto apply isn't offered, and openplan refuses an apply that asks for it

#### Scenario: Plan with Auto apply ticked

- **WHEN** Auto apply is ticked and you press Plan
- **THEN** the run only plans

#### Scenario: Coming back to Runs

- **WHEN** you tick Auto apply, go to another tab and come back
- **THEN** it is no longer ticked

### Requirement: Say why a run can't be started

While a run can't be started, the page MUST lock Plan and Apply, and say why before anyone tries.

#### Scenario: Nothing in the way

- **WHEN** you may operate the stack, the template's runs have loaded, no run is going, no plan waits for approval, and the template isn't being destroyed and has no destroy that stopped partway
- **THEN** Plan and Apply can be pressed

#### Scenario: Someone who may only look

- **WHEN** you can see the stack but not operate it
- **THEN** both are locked, and the page says that starting a run needs operator access

#### Scenario: A destroy is under way

- **WHEN** you may operate the stack, and what the template made is being destroyed
- **THEN** both are locked, and the page says that a destroy is in progress

#### Scenario: A destroy that stopped partway

- **WHEN** you may operate the stack, and the template's destroy stopped partway
- **THEN** both are locked, and the page says that the template can only be destroyed again, from Settings

#### Scenario: The runs are still loading

- **WHEN** nothing else is in the way, and the template's runs haven't loaded yet
- **THEN** both are locked, and the page says that the runs are loading

#### Scenario: The runs can't be loaded

- **WHEN** nothing else is in the way, and the template's runs can't be loaded
- **THEN** both are locked, and the page says that they wait until the runs load

#### Scenario: A run is going

- **WHEN** nothing else is in the way, and a run of the template is going
- **THEN** both are locked, and the page says which run to wait for

#### Scenario: A plan waits

- **WHEN** nothing else is in the way, and a plan of the template waits for approval
- **THEN** both are locked, and the page says which run to apply or discard first

#### Scenario: Several things in the way

- **WHEN** more than one of these is in the way
- **THEN** the page gives one reason: first that you may only look, then the destroy, then the runs

### Requirement: Point to what waits on a person

The page MUST point to a plan that waits for approval, and to a destroy that stopped partway, and lead to the run.

#### Scenario: A plan to approve

- **WHEN** a plan of the template waits for approval
- **THEN** a notice says who planned it, when, and how many resources it would add, change and destroy, and Review plan leads to its run

#### Scenario: A destroy to approve

- **WHEN** the plan that waits is a destroy's
- **THEN** the notice says that it is a destroy

#### Scenario: A destroy that needs another try

- **WHEN** the template's destroy stopped partway, and its run is in the list
- **THEN** a notice says that some resources may still exist, and View run leads to the last destroy that failed

### Requirement: Keep every run

The page MUST list every run of the template, newest first, a page at a time, with what it changes, when it started and who started it.

#### Scenario: The order of the list

- **WHEN** the runs are listed
- **THEN** the newest comes first

#### Scenario: One run in the list

- **WHEN** a run is listed
- **THEN** its row says its number, its status, when it started and who started it, and the number leads to the run's page

#### Scenario: What a run changes

- **WHEN** a run's plan found something to change
- **THEN** its row says how many resources it adds, changes and destroys

#### Scenario: A destroy in the list

- **WHEN** a run is a destroy
- **THEN** its row is marked as one, a destroy that failed too

#### Scenario: More runs than one page

- **WHEN** you choose Load more
- **THEN** the next older runs appear under those already shown

#### Scenario: The next page fails

- **WHEN** Load more fails
- **THEN** the runs already shown stay, and you can try again

#### Scenario: A template that never ran

- **WHEN** the template has no runs
- **THEN** the page says so

#### Scenario: Deciding from the list

- **WHEN** a plan waits for approval, and you may approve it
- **THEN** the list offers no way to approve or discard it, only the way to its run

### Requirement: Say where each run is

A run's status MUST be one of twelve words: queued, planning, applying, waiting for approval, approved, applied, planned, no changes, destroyed, plan failed, apply failed or discarded.

#### Scenario: A run that hasn't begun

- **WHEN** a run hasn't begun
- **THEN** its status is queued

#### Scenario: A run at work

- **WHEN** a run started without Auto apply is at work
- **THEN** its status is planning, then applying once its plan is approved and the apply has begun, for a destroy too

#### Scenario: A plan that waits or was approved

- **WHEN** a run's plan waits, or was approved and the apply hasn't begun
- **THEN** its status is waiting for approval, or approved

#### Scenario: A run that did what was asked

- **WHEN** a run ended well, and its plan had found something to change
- **THEN** its status is planned for a plan, applied for an apply, and destroyed for a destroy

#### Scenario: A run that found nothing to change

- **WHEN** a run started without Auto apply ended because its plan found nothing to change
- **THEN** its status is no changes

#### Scenario: A run that failed

- **WHEN** a run started without Auto apply failed
- **THEN** its status is plan failed if it had no plan yet, and apply failed if it had, for a destroy too

#### Scenario: A plan that was discarded

- **WHEN** someone discarded a run's plan
- **THEN** its status is discarded

#### Scenario: A run with Auto apply

- **WHEN** a run was started with Auto apply
- **THEN** its status is applying from the moment it begins, even while it is still planning, and then applied or apply failed. It says applied even when there was nothing to change

#### Scenario: What a status leaves out

- **WHEN** a run is at work or failed
- **THEN** its status doesn't name the step it is on, or the one it failed at

## Why These Decisions

**A plan is approved or discarded on its run, never from the list** (owner, 2026-10-03): so that someone reads it first.

**A status is one of a fixed list of words** (owner, 2026-12-03): it used to name the operation, the step and what went wrong too, which made dozens of phrases, where a status should be a word you have seen before.
