# Every page

## Purpose

What holds on every page once you are signed in, so no page's own spec repeats it: the top bar, what you may open, loading and failing, what you typed, keeping up to date, and being asked first. Each page's address, and who may open it, is in its own spec.

## Requirements

### Requirement: Say which section you are in

The top bar MUST mark the section you are in. openplan's address with no page after it MUST open Stacks.

#### Scenario: The section you are in

- **WHEN** you are on a page of a section the top bar offers you
- **THEN** the top bar marks that section, and no other

#### Scenario: The bare address

- **WHEN** you open openplan at its address with no page after it
- **THEN** Stacks opens

### Requirement: Open a page at its top

A page you open MUST start at its top. A stack's page stays around the pages under its address, and a registered template's around its tabs, so going from one of those to another isn't opening a page, unless it is a run you open.

#### Scenario: From far down another page

- **WHEN** you are scrolled down on a page, and choose a link to another
- **THEN** the page it opens starts at its top

### Requirement: Say who is signed in, and let them log out

The top bar MUST name the person signed in, and let them log out.

#### Scenario: Who is signed in

- **WHEN** you are signed in
- **THEN** the top bar shows your name

#### Scenario: Logging out

- **WHEN** you choose Log out
- **THEN** you are signed out, and have to sign in to go on

### Requirement: Say which openplan is running

The top bar MUST show the version openplan's server says it runs.

#### Scenario: A release

- **WHEN** the server runs a release
- **THEN** its version is shown, such as v0.6.0

#### Scenario: A published build that isn't a release

- **WHEN** the server runs a published build that isn't a release
- **THEN** the first 7 characters of its commit are shown, as GitHub shows it

#### Scenario: A version that isn't known

- **WHEN** the server hasn't said which version it runs, or can't
- **THEN** no version is shown, and no error

### Requirement: Offer only what you may open

The top bar MUST offer only the sections you may open. A page you may not open MUST say so, except that a stack you can't see MUST look the same as one that isn't there. Each MUST lead back to Stacks.

#### Scenario: Someone with no role

- **WHEN** you open openplan with no role anywhere
- **THEN** the top bar offers Stacks, and nothing else

#### Scenario: Someone with a role

- **WHEN** you open openplan with a role on the platform or on any stack, and aren't a platform admin
- **THEN** the top bar offers Stacks and Templates, and not Access

#### Scenario: A platform admin

- **WHEN** you open openplan as a platform admin
- **THEN** the top bar offers Stacks, Templates and Access

#### Scenario: A page your role doesn't open

- **WHEN** you open a page of a stack you can see, or Templates, Register template, Access or Create stack, without the role that page needs
- **THEN** it says "Not permitted", and leads back to Stacks

#### Scenario: A stack you can't see

- **WHEN** you open a stack that isn't there, or that you can't see
- **THEN** it says "Page not found" for both, never which of the two it is, and leads back to Stacks

#### Scenario: An address that isn't a page

- **WHEN** you open an address that is no page of openplan
- **THEN** it says "Page not found", and leads back to Stacks

### Requirement: Never call a list empty before it is known to be

A page MUST NOT say there is nothing to list while the list is loading for the first time, or when it couldn't be loaded.

#### Scenario: Still loading

- **WHEN** a list of stacks, registered templates, variables, Environment entries or people with access is loading for the first time
- **THEN** the page says it is loading

#### Scenario: A stack that hasn't loaded

- **WHEN** you open a stack's page and the stack is still loading
- **THEN** nothing shows under the top bar, so you are never told, even for a moment, that you may not open it

#### Scenario: A list that can't be loaded

- **WHEN** you open a page and its list of stacks, registered templates, runs, Environment entries or people with access, or the variables on a Variables tab, can't be loaded because of a fault, while openplan is otherwise up
- **THEN** the page says what couldn't be loaded, and offers Retry, which loads it again

### Requirement: Say when openplan is at fault

Once you are in openplan, a page that openplan fails to load MUST say so, but not at the first failure.

#### Scenario: A page that fails to load

- **WHEN** you are in openplan with your browser online, and what a page shows fails to load because openplan failed or couldn't be reached
- **THEN** it is tried three more times, over about 6 seconds, before the page says so

#### Scenario: openplan can't answer for now

- **WHEN** you are in openplan and go to a page that can't be loaded because openplan can't answer for now
- **THEN** the page says "Service unavailable", and Retry loads it again

#### Scenario: A request to quote

- **WHEN** openplan itself fails at something you asked it to create, change, run or delete, or at loading the stacks, what needs attention, the registered templates, a template's runs, an Environment or who has access, and the page doesn't say "Service unavailable"
- **THEN** the message has a request ID, to quote to whoever runs openplan

### Requirement: Keep what you typed

A form openplan refuses MUST keep what you typed. Create stack, a stack's Settings, Register template, Add template, Change revision, Variables and Environment MUST also put off the trip to sign in again.

#### Scenario: A form that is refused

- **WHEN** openplan refuses what you typed into a form
- **THEN** what you typed stays, and the page says why

#### Scenario: A session about to end

- **WHEN** you are using openplan, have typed something into one of those forms and haven't sent it, and your session is about to end
- **THEN** openplan waits, for up to 2 minutes, before it takes you to sign in, and what you haven't sent by then is lost

### Requirement: Take each press once

A button MUST NOT make a change twice because it was pressed twice.

#### Scenario: Pressing it again

- **WHEN** you press a button again while the change you asked for is still being made
- **THEN** the change is made once

### Requirement: Keep up without a reload

The page in front of you MUST keep up by itself with runs, with what needs a person, and with a sync that was under way when it opened or that you started there.

#### Scenario: A run under way

- **WHEN** a run is under way, and you have its page or its template's list of runs open
- **THEN** the page keeps up with the run until it ends

#### Scenario: A run someone else starts

- **WHEN** someone else starts a run on a template whose list of runs you have open
- **THEN** the run is listed within about 30 seconds

#### Scenario: Something new that needs a person

- **WHEN** something starts to need a person while you have Stacks or Needs attention open
- **THEN** the page shows it within about 30 seconds

#### Scenario: A template that is syncing

- **WHEN** a template was syncing when you opened its page or the list of templates, or you started its sync on its page
- **THEN** the page keeps up with the sync until it ends

### Requirement: Say when things happened

A time MUST give its exact moment when you point at it. One that says how long ago something happened MUST stay right as time passes.

#### Scenario: In the last six days

- **WHEN** a time says how long ago something happened, and that was today or on one of the six days before
- **THEN** it says so in words, such as "3 hours ago" or "yesterday"

#### Scenario: Seven days ago or longer

- **WHEN** a time says how long ago something happened, and that was seven days before today or earlier
- **THEN** it gives the date, with the year if it isn't this one

#### Scenario: As time passes

- **WHEN** you leave the page open
- **THEN** a time that says how long ago something happened moves on by itself

#### Scenario: The exact time

- **WHEN** you point at a time, or reach by keyboard one that isn't part of a link or a button
- **THEN** it shows what happened then, the day, and the time to the second, in your own time zone and in UTC

### Requirement: Ask before deleting or destroying

openplan MUST ask before it deletes a stack or a registered template, approves a destroy, ends a run or disconnects AWS, and MUST say when a delete is done.

#### Scenario: Before it does it

- **WHEN** you choose to delete a stack or a registered template, approve a destroy, end a run or disconnect AWS
- **THEN** openplan asks first, and does nothing until you confirm

#### Scenario: How it asks

- **WHEN** openplan asks
- **THEN** the question opens in the page itself, not in a window over it, and Cancel has the focus, so Enter or Escape cancels

#### Scenario: After a delete

- **WHEN** you wait on the page until the stack or registered template is deleted
- **THEN** you are taken to the list it was in, which says what was deleted

### Requirement: Act at once where no question is wanted

openplan MUST approve or discard a plan that isn't a destroy, change or remove someone's access, and delete an Environment entry at once.

#### Scenario: Approving or discarding a plan

- **WHEN** you approve or discard a plan that isn't a destroy
- **THEN** it happens at once

#### Scenario: Changing or removing access

- **WHEN** you change someone's role or remove it, your own included
- **THEN** it happens at once

#### Scenario: Deleting an Environment entry

- **WHEN** you delete a secret or a variable from an Environment
- **THEN** it happens at once

### Requirement: Tell two installs of one template apart

A page MUST tell apart two templates that go by the same name on one stack.

#### Scenario: The same name twice on a stack

- **WHEN** two templates on a stack go by the same name
- **THEN** each name is followed by that template's key (a short name of its own, which only the API can set), or by the end of its ID if nobody gave it one

### Requirement: Say where a link leaves openplan

A link out of openplan MUST leave openplan open, and say so to a screen reader.

#### Scenario: A link to GitHub or AWS

- **WHEN** you follow a link to GitHub or AWS
- **THEN** it opens in a new tab, and its name tells a screen reader that it will

### Requirement: Offer to copy only where it works

A page MUST offer a copy button only where the browser lets it copy.

#### Scenario: A browser that can't copy

- **WHEN** the browser gives openplan no clipboard, as over plain http
- **THEN** there are no copy buttons, and what they would copy is still on the page: as text to select, or as the address Open AWS leads to

### Requirement: Let the keyboard past the top bar

A page MUST let someone who uses the keyboard go straight to its content.

#### Scenario: The first Tab

- **WHEN** you press Tab before anything on the page has the focus
- **THEN** Skip to content is offered, and leads past the top bar

## Why These Decisions

**A plan is approved or discarded in one press, and only approving a destroy asks first** (owner, 2026-10-19): there is to be no friction in reviewing a plan.

**Changing access happens at once, with no undo, your own included** (owner, 2026-10-19).

**Deleting an Environment entry doesn't ask** (owner, 2026-10-23).

**A shared name gets a tag from the key** (owner, 2026-12-15): two installs of one template go by the template's name, so the name alone can't tell them apart.
