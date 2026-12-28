# Needs attention

## Purpose

Be the one queue of everything waiting on a person, worst first, across every stack. The page is `/stacks/attention`, open to anyone signed in.

## Requirements

### Requirement: List what needs a person

The page MUST list every plan waiting for approval, every template whose last run was a plan or an apply that failed, and every template whose destroy stopped partway, on every stack you can see.

#### Scenario: Whose stacks

- **WHEN** something needs a person
- **THEN** it is listed if you can see its stack, and not otherwise

#### Scenario: A plan waits

- **WHEN** a plan waits for approval
- **THEN** it is listed under Waiting for approval

#### Scenario: Something failed

- **WHEN** a template's last run was a plan or an apply that failed
- **THEN** it is listed under Plan or apply failed

#### Scenario: A destroy stopped partway

- **WHEN** a template's destroy had begun to destroy things and stopped before it finished, and no other has begun to since
- **THEN** it is listed under Destroy failed

#### Scenario: A template that ran again

- **WHEN** a template has run again since its plan or apply failed
- **THEN** the failure is no longer listed

#### Scenario: A destroy that is tried again

- **WHEN** a template's destroy stopped partway, and another one was asked for that hasn't begun to destroy anything
- **THEN** the one that stopped is still listed

### Requirement: Put the worst first

The page MUST put first what may have left infrastructure half changed.

#### Scenario: The order of the groups

- **WHEN** things of each kind are listed
- **THEN** Destroy failed comes first, then Plan or apply failed, then Waiting for approval

#### Scenario: A kind with nothing in it

- **WHEN** nothing of a kind is listed
- **THEN** its group isn't there

#### Scenario: Several things on one stack

- **WHEN** a group holds several things on one stack
- **THEN** they are together under the stack's name, a failed apply before a failed plan, then the newest first

#### Scenario: Several stacks in one group

- **WHEN** a group holds things on several stacks
- **THEN** a stack with a failed apply comes before those without, and among those without, the one with the newest comes first

#### Scenario: Several stacks with a failed apply

- **WHEN** several stacks in a group have a failed apply
- **THEN** the one whose apply failed last comes first, even if a plan has failed on another since

### Requirement: Say what each one means

The page MUST say what happened to each, and what that means for the infrastructure.

#### Scenario: What a waiting plan would do

- **WHEN** a plan waits for approval
- **THEN** its row says who planned it, when, and how many resources it would add, change and destroy

#### Scenario: A plan that failed

- **WHEN** a plan failed
- **THEN** its row says that nothing was changed

#### Scenario: An apply that failed

- **WHEN** an apply failed
- **THEN** its row says that some changes may have been made

#### Scenario: What a failed destroy leaves

- **WHEN** a destroy had begun to destroy things, and stopped before it finished
- **THEN** its row says that some resources may still exist

#### Scenario: When it failed

- **WHEN** a plan or an apply failed
- **THEN** its row says when it stopped

### Requirement: Lead to where each is dealt with

The page MUST lead from each to its run, its template and its stack.

#### Scenario: Reviewing a plan

- **WHEN** a plan waits for approval
- **THEN** Review plan leads to its run

#### Scenario: Seeing what failed

- **WHEN** something failed, and openplan still has its run
- **THEN** View run leads to the run that failed

#### Scenario: Its template and its stack

- **WHEN** something is listed
- **THEN** its name leads to the template, and the stack's name above it to the stack

### Requirement: Say when there is nothing

The page MUST say so when nothing needs a person, and MUST NOT say so when it couldn't find out.

#### Scenario: Nothing to list

- **WHEN** no stack you can see has anything this page lists
- **THEN** the page says nothing needs attention, and leads back to Stacks

#### Scenario: The list can't be loaded

- **WHEN** you open the page and its list can't be loaded because of a fault, while openplan is otherwise up
- **THEN** it says that what needs attention couldn't be loaded, rather than that there is nothing, and offers Retry, which loads it again

### Requirement: Lead back to Stacks

The page MUST lead back to Stacks, whatever it lists.

#### Scenario: Going back to the stacks

- **WHEN** something is listed
- **THEN** a link above the page's title leads back to Stacks

## Why These Decisions

**Failures come before plans that wait, failed destroys first** (owner, 2026-12-19): every failed destroy may have left resources behind. The next group mixes applies, which may have too, with plans, which changed nothing. A plan that waits has changed nothing yet.
