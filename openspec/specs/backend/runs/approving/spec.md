# Approving, discarding and ending runs

## Purpose

When openplan carries out what a run planned, and when someone can approve a plan, discard it or end a run: what the server does, whatever page it is asked from. Which role each of these takes is in `backend/auth/roles`.

## Requirements

### Requirement: Wait for an approval

The system MUST NOT carry out what an apply or a destroy planned before someone approves it, except for an apply that was started to skip the approval.

#### Scenario: A plan with changes

- **WHEN** a destroy, or an apply that wasn't started to skip the approval, has made a plan with changes
- **THEN** the run waits for approval, and nothing in that plan is carried out until it is approved

#### Scenario: A plan with no changes

- **WHEN** the plan of a destroy, or of an apply that wasn't started to skip the approval, has no changes
- **THEN** the run ends, and there is nothing to approve

#### Scenario: An apply that skips the approval

- **WHEN** someone who may approve plans on the stack starts an apply that skips the approval
- **THEN** what it plans is applied, and nobody is asked

#### Scenario: Anything else that asks to skip it

- **WHEN** someone starts a destroy, or a plan on its own, and asks to skip the approval
- **THEN** it is refused, and no run starts

### Requirement: Approve only a plan that still holds

The system MUST take an approval only for a plan that waits for one, and that still matches the template's variables and revision.

#### Scenario: A plan that waits

- **WHEN** someone who may approve it approves a plan that waits and still matches
- **THEN** the run is approved, and the plan it goes on to apply is that very one, not a new one

#### Scenario: A plan someone got to first

- **WHEN** someone approves a plan that was approved or discarded already
- **THEN** it is refused, and nothing more starts

#### Scenario: A plan that no longer matches

- **WHEN** someone approves a plan that waits, and the template's variables or revision aren't the ones it was made for any more
- **THEN** it is refused, the plan still waits, and nothing is applied

### Requirement: One run at a time

A template on a stack MUST NOT have two unfinished runs. A run is unfinished while it is queued or going, while its plan waits for approval, and while an approved plan waits to be applied.

#### Scenario: A second run

- **WHEN** someone starts a run of a template that has an unfinished one
- **THEN** it is refused and, unless the unfinished run is a destroy, the answer says which run is in the way

#### Scenario: Another template on the stack

- **WHEN** a template has a run going, and someone starts one of another template on the same stack
- **THEN** the first run doesn't stop it

### Requirement: Keep what a run was started with

The system MUST refuse a change of a template's variables or revision that someone asks for while the template has an unfinished run.

#### Scenario: A change during a run

- **WHEN** someone asks to change a template's variables or its revision while it has an unfinished run
- **THEN** it is refused, both stay as they were and, unless the unfinished run is a destroy, the answer says which run is in the way

### Requirement: Discard a plan until its apply starts

The system MUST let anyone who may start runs on a stack discard a plan there that waits for approval or was approved, whoever started or approved it, until its apply starts.

#### Scenario: A plan someone else started

- **WHEN** someone who may start runs on the stack discards a plan that waits for approval, and that someone else started
- **THEN** the run is discarded, it can't be approved any more, and it says who discarded it

#### Scenario: A plan that was approved

- **WHEN** someone who may start runs on the stack discards an approved plan before its apply starts
- **THEN** the run is discarded, and nothing in that plan is applied

#### Scenario: An apply that has started

- **WHEN** someone discards a run whose apply has started
- **THEN** it is refused, and the apply goes on

### Requirement: End only a run that nothing will finish

The system MUST refuse to end a run by hand unless it finds nothing that would finish it.

#### Scenario: A run nothing will finish

- **WHEN** someone who may start runs on the stack ends a run that shows as queued or running, and openplan finds nothing that would finish it
- **THEN** the run ends as failed

#### Scenario: An apply that was ended

- **WHEN** the run that was ended this way is an apply or a destroy
- **THEN** it says that the infrastructure may have changed if its apply had started, and to plan again

#### Scenario: A run still at work

- **WHEN** someone ends a run, and openplan finds that it is still being carried out
- **THEN** it is refused, and the run goes on

#### Scenario: openplan can't find out

- **WHEN** someone ends a run, and openplan can't find out whether anything would finish it
- **THEN** the run isn't ended, and stays as it was

#### Scenario: Ending a plan that waits

- **WHEN** someone ends a run whose plan waits for approval
- **THEN** it is refused, and the plan still waits, to be approved or discarded

## Why These Decisions

**Anyone who may start runs on a stack can discard anyone's plan there, and openplan says who did** (owner, 2026-12-23): a discard can throw away a plan that someone else approved.
