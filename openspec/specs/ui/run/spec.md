# Run

## Purpose

Let someone decide on a plan, and find out what a run did, or why it failed. The page is `/stacks/<id>/templates/<id>/runs/<number>`, open to anyone who can see the stack. The words for a run's status are in the spec for Runs.

## Requirements

### Requirement: Open the run its address names

The page MUST open the run whose number is in its address, however old, and lead back to the template's runs.

#### Scenario: An old run

- **WHEN** you open a run that is further back than the template's list of runs has loaded
- **THEN** it opens

#### Scenario: A number no run has

- **WHEN** the template has no run with the number in the address
- **THEN** the page says so

#### Scenario: Back to the runs

- **WHEN** you choose Runs above the run
- **THEN** the template's list of runs opens

### Requirement: Say what the run is

The page MUST say which run it is and its status, when it started and finished, what it changes, and which code it ran.

#### Scenario: Which run

- **WHEN** a run is open
- **THEN** its number and its status are at the top, the status in the same words as in the list of runs

#### Scenario: A destroy

- **WHEN** the run is a destroy
- **THEN** it is marked as one, beside its number

#### Scenario: When it ran

- **WHEN** the run has finished
- **THEN** the page says when it started and when it finished

#### Scenario: A run that hasn't finished

- **WHEN** the run hasn't finished, and that includes a plan that waits
- **THEN** the page says when it started, and that it hasn't finished

#### Scenario: How much it changes

- **WHEN** the run's plan found something to change
- **THEN** the page says how many resources it adds, changes and destroys

#### Scenario: Which code it ran

- **WHEN** a run is open
- **THEN** the page names the branch or tag its code came from, and the commit

### Requirement: Say who started it, approved it and discarded it

The page MUST name who started the run, who approved the plan it applied, and who discarded its plan, and say when it was started and when its plan was discarded.

#### Scenario: Who started it

- **WHEN** a run is open
- **THEN** the page names who started it, and when

#### Scenario: Who approved it

- **WHEN** a run's plan was approved, and its apply has begun
- **THEN** the page names who approved it, and when its apply began

#### Scenario: A run with Auto apply

- **WHEN** a run was started with Auto apply
- **THEN** the page names whoever started it as its approver, at the time they started it, and says that it was auto-approved

#### Scenario: Who discarded it

- **WHEN** a run's plan was discarded
- **THEN** the page names who discarded it, and when

### Requirement: Show everything a plan would change

The page MUST list every resource a plan changes, with what goes away at the top, or say that it doesn't have them all, so that nobody approves blind.

#### Scenario: The list of changes

- **WHEN** openplan lists all of a plan's changes, and there are no more than 50
- **THEN** each resource it changes has a row

#### Scenario: The order of the changes

- **WHEN** a plan's changes are listed
- **THEN** those it replaces come first, then those it destroys, updates and creates, and last those it only stops managing, imports or moves, each group in order of name

#### Scenario: What happens to one resource

- **WHEN** a resource is in the list
- **THEN** its row says what the plan does to it, and why if openplan can tell: what forces it to be replaced, what changes in it, or why it goes

#### Scenario: A resource the plan stops managing

- **WHEN** a plan stops managing a resource without destroying it
- **THEN** its row says that the resource is left running

#### Scenario: A resource that is moved or imported

- **WHEN** a plan moves a resource to another name, or imports one that already exists
- **THEN** its row says what it was called before, or which existing resource it imports

#### Scenario: Opening a resource

- **WHEN** you open a resource in the list, and openplan can show all its values
- **THEN** it shows what changes in it, before and after, marks what forces it to be replaced, and counts what stays the same

#### Scenario: A sensitive value

- **WHEN** the plan marks a value of a resource as sensitive
- **THEN** the list of changes says that it is sensitive where that value would be

#### Scenario: A sensitive value that changes

- **WHEN** a plan changes a value that it marks as sensitive, in a resource that is in the list and isn't too large to show
- **THEN** the list of changes says that it changes, and shows it neither before nor after

#### Scenario: One of the run's secrets for another

- **WHEN** a plan changes a value from one of the run's secrets to another, in a resource that is in the list and isn't too large to show
- **THEN** the list of changes says that it changes

#### Scenario: Values too large to show

- **WHEN** the values of a resource in the list are too large for openplan to show, before or after
- **THEN** the list of changes says so, and that the plan's log has what changes

#### Scenario: Once it is applied

- **WHEN** an apply or a destroy has succeeded
- **THEN** the list says what was done, such as created, rather than what would be

#### Scenario: An apply that didn't finish

- **WHEN** an apply or a destroy failed, or its plan was discarded
- **THEN** the list still says what the plan would do, such as create, rather than what was done

#### Scenario: One kind of change at a time

- **WHEN** the list holds more than one kind of change
- **THEN** you can narrow it to one kind, and each kind says how many of them the list holds

#### Scenario: Only one kind of change

- **WHEN** every change in the list is of one kind
- **THEN** there is nothing to narrow the list by

#### Scenario: More than 50 changes

- **WHEN** the list holds more than 50 changes
- **THEN** the first 50 show, and you can ask for more

#### Scenario: More changes than openplan lists

- **WHEN** a plan has more changes than openplan lists
- **THEN** the page says how many it lists out of how many the plan has, and that the plan's log has them all

#### Scenario: Which changes openplan leaves out

- **WHEN** a plan has more changes than openplan lists
- **THEN** it leaves out the end of the list, so what goes away is the last to be left out

#### Scenario: Changes openplan can't list

- **WHEN** openplan couldn't make the list of a plan's changes
- **THEN** Changes says so, and that the plan's log has them all

#### Scenario: A plan that isn't finished

- **WHEN** a run started without Auto apply is still planning
- **THEN** Changes says that they appear when the plan finishes

#### Scenario: A plan with nothing to change

- **WHEN** a run ended because its plan found nothing to change
- **THEN** Changes says that it changes nothing

#### Scenario: A plan that changes only outputs

- **WHEN** a plan changes the template's outputs and none of its resources
- **THEN** Changes says that no resource changes

#### Scenario: A plan that failed

- **WHEN** a run started without Auto apply failed before it had a plan
- **THEN** Changes says that the run changes nothing

#### Scenario: A run with Auto apply that is still at work

- **WHEN** a run started with Auto apply is at work, and its plan's changes aren't listed yet
- **THEN** Changes says that they appear there if the plan has any

#### Scenario: A run with Auto apply that failed early

- **WHEN** a run started with Auto apply failed before its plan's changes were listed
- **THEN** Changes says so, and that the run's log says what happened

### Requirement: Let the right people decide

The page MUST offer a plan that waits to those who may approve it, and let them approve exactly that plan. Whoever may operate the stack MUST be able to discard it.

#### Scenario: Someone who may approve

- **WHEN** a plan that isn't a destroy's waits, and you may approve it
- **THEN** Approve and Discard are offered

#### Scenario: Someone who may only operate

- **WHEN** a plan waits, and you may operate the stack but not approve its plans
- **THEN** Discard is offered, and neither Approve nor, on a destroy, Destroy is

#### Scenario: Someone who may only look

- **WHEN** a plan waits, and you can see the stack but not operate it
- **THEN** you are offered no way to approve or discard it

#### Scenario: Approving a plan

- **WHEN** you approve a plan
- **THEN** what is applied is exactly that plan, not a new one

#### Scenario: Discarding a plan

- **WHEN** you discard a plan
- **THEN** the run is discarded, and nothing is applied

#### Scenario: A decision that is refused

- **WHEN** openplan refuses your decision, as when someone else decided first
- **THEN** the page says why

#### Scenario: Nothing to decide

- **WHEN** the run doesn't wait for approval
- **THEN** neither Approve nor Discard is offered

### Requirement: Say what a destroy removes before it is approved

The page MUST say how many resources a destroy removes, and that it can't be undone, before you confirm it.

#### Scenario: A destroy that waits

- **WHEN** a destroy's plan waits, and you may approve it
- **THEN** Destroy is offered in place of Approve

#### Scenario: Choosing Destroy

- **WHEN** you choose Destroy
- **THEN** the question names how many resources it destroys, and says that it can't be undone

### Requirement: End a run that has died

The page MUST let someone who may operate the stack end a run that is queued, planning or applying, but only when openplan finds nothing that would finish it.

#### Scenario: A run queued or at work

- **WHEN** a run is queued, planning or applying, and you may operate the stack
- **THEN** End run is offered

#### Scenario: Choosing End run

- **WHEN** you choose End run
- **THEN** the question says that it is only for a run that has died, and, for an apply or a destroy, to plan again before you rely on the stack

#### Scenario: Ending a run that has died

- **WHEN** you confirm, and openplan finds nothing that would finish the run
- **THEN** the run ends as failed, and, for an apply or a destroy, says to plan again before you rely on the stack

#### Scenario: Ending a run that still works

- **WHEN** you confirm, and openplan finds that the run is still at work
- **THEN** it goes on, and the page says why it wasn't ended

#### Scenario: Someone who may not operate

- **WHEN** you can see the stack but not operate it
- **THEN** End run isn't offered

#### Scenario: A run that has finished

- **WHEN** the run has finished
- **THEN** End run isn't offered

### Requirement: Open on what matters and stay there

The page MUST open on the plan's changes, or on the logs while the run is at work or about to apply, once it failed, or when there are no changes to read. It MUST then stay there until you turn to the other or approve the plan.

#### Scenario: Changes to read

- **WHEN** you open a run that waits for approval, or that ended without failing, and its plan's changes are listed
- **THEN** it opens on Changes

#### Scenario: Opening a run at work

- **WHEN** you open a run that is planning or applying
- **THEN** it opens on Logs, even when its plan's changes are listed

#### Scenario: Opening an approved run

- **WHEN** you open a run whose plan was approved and whose apply hasn't begun
- **THEN** it opens on Logs, even when its plan's changes are listed

#### Scenario: Opening a run that failed

- **WHEN** you open a run that failed
- **THEN** it opens on Logs, even when its plan's changes are listed

#### Scenario: No changes to read

- **WHEN** you open a run whose plan found nothing to change, or whose changes openplan couldn't list
- **THEN** it opens on Logs

#### Scenario: Choosing the other

- **WHEN** you choose Changes or Logs
- **THEN** it takes the place of the other

#### Scenario: The run moves on while you read

- **WHEN** a plan finishes or a run fails while you have it open
- **THEN** you stay on the Changes or the Logs you were reading

#### Scenario: Approving while you read the changes

- **WHEN** you approve a plan, and openplan takes your approval
- **THEN** the page turns to Logs, where the apply shows next

### Requirement: Show what each command printed

The page MUST show what each of the run's commands printed, as it runs and after, or say that it is gone.

#### Scenario: The commands of a run

- **WHEN** the run's commands are listed
- **THEN** each has a row, in the order they ran, under Plan or under Apply

#### Scenario: Who started the plan and who approved the apply

- **WHEN** the run's commands are listed
- **THEN** Plan says who started it and when, and Apply says who approved it, or who started it if it was started with Auto apply

#### Scenario: How long a command took

- **WHEN** a command has finished
- **THEN** its row says when it started and how long it took

#### Scenario: The newest command

- **WHEN** Logs opens
- **THEN** what the newest command printed is open, and the earlier ones are closed

#### Scenario: The next command starts while you read

- **WHEN** the run's next command starts while you read what one printed
- **THEN** the new one opens, and the one you are reading stays open

#### Scenario: An earlier command

- **WHEN** you open the row of an earlier command
- **THEN** it shows what that command printed

#### Scenario: A command at work

- **WHEN** a command is running and its row is open
- **THEN** what it prints shows as it is written

#### Scenario: More than can be followed

- **WHEN** a running command prints more than openplan shows live
- **THEN** the page says where it stopped showing it, and offers the full log once the command has ended and its log is stored

#### Scenario: Some of it was missed

- **WHEN** a command you followed has ended, its log is stored, and some of it never showed
- **THEN** the page says so, and offers the full log

#### Scenario: Loading the full log

- **WHEN** you choose Load the full log
- **THEN** the full log takes the place of what showed live

#### Scenario: A log that was lost

- **WHEN** you open a command whose log was lost
- **THEN** its row says that it was lost, and why

#### Scenario: No commands yet

- **WHEN** no command of the run has started
- **THEN** the page says that there are no logs yet, or, once the run has finished, that there are none

### Requirement: Lead with why it failed

When a run failed, the page MUST lead with the command that failed and what it printed, over openplan's own error.

#### Scenario: A command that failed

- **WHEN** a command of the run failed and printed why, and openplan knows which command it was
- **THEN** the page names the command, and shows what it printed about the failure

#### Scenario: What openplan says about it

- **WHEN** a command of the run failed and printed why
- **THEN** openplan's own error shows only when you choose Show details

#### Scenario: A run that failed outside a command

- **WHEN** a run failed and no command printed why
- **THEN** the page shows openplan's own error

### Requirement: Tell loading and failing from nothing to show

The page MUST say when the run, its changes or its logs are loading or couldn't be loaded, rather than show nothing.

#### Scenario: Still loading

- **WHEN** the run, its changes or its logs are loading
- **THEN** the page says which

#### Scenario: The run can't be loaded

- **WHEN** you open a run and it can't be loaded because of a fault, while openplan is otherwise up
- **THEN** the page says so and offers Retry, which loads it again

#### Scenario: The changes can't be loaded

- **WHEN** the changes of the run's plan can't be loaded
- **THEN** Changes says so and offers Retry, which loads them again

#### Scenario: The logs can't be loaded

- **WHEN** the list of the run's logs can't be loaded
- **THEN** Logs says so, rather than that there are none

#### Scenario: One log can't be loaded

- **WHEN** what one command printed can't be loaded, or can no longer be followed live
- **THEN** its row says so

## Why These Decisions

**The list says that a sensitive value changes** (owner, 2026-12-30): whoever approves a plan reads the list, and the log is not where they look.

**The list of changes is the whole review** (owner, 2026-10-19): what goes away comes first in it, so the page adds no warning about it, and nothing to tick for each resource.

**Each kind of change shows its count** (owner, 2026-10-27): the count is what a reviewer picks by.
