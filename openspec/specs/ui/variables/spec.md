# Variables

## Purpose

Show and change the values one installed template runs with. The page is the template's Variables tab, `/stacks/<id>/templates/<id>/variables`. Anyone who can see the stack can open it, and only someone who may operate the stack can change anything. Add template and Change revision ask for values with the same boxes, so what this spec says of a box, and of a value that is refused, holds there too.

## Requirements

### Requirement: Show what the template takes

The page MUST show every variable of the revision the template is set to, with what it is for and, unless it is sensitive, its value. It MUST show the type of a variable whose box is empty or takes JSON.

#### Scenario: The values it has

- **WHEN** you open Variables, and it has loaded
- **THEN** every variable of the revision the template is set to is there, in order of name, and each box holds the value saved for it

#### Scenario: A required variable

- **WHEN** a variable is required
- **THEN** its name has a * after it

#### Scenario: What a variable is for

- **WHEN** the template describes a variable
- **THEN** the description is under it

#### Scenario: Text, a number or a boolean

- **WHEN** a variable that isn't sensitive is text, a number or a boolean
- **THEN** its box takes one line, and shows the type while it is empty

#### Scenario: Any other type

- **WHEN** a variable that isn't sensitive is a list, a map or anything else, or has no type
- **THEN** its value is typed as JSON, with its type above the box, or the word "any" when it has none

#### Scenario: A template that takes nothing

- **WHEN** the revision takes no variables
- **THEN** the page says so

### Requirement: Save only a real change

The page MUST let you save once a value really changed, and not before.

#### Scenario: Nothing changed

- **WHEN** no value has changed
- **THEN** Save variables can't be pressed

#### Scenario: Only the spacing of JSON changed

- **WHEN** you change only the spaces or the line breaks between the parts of a JSON value
- **THEN** Save variables can't be pressed

#### Scenario: A value you change

- **WHEN** you change one value and save it
- **THEN** the new value is kept, and so is what the other boxes hold, except spaces at the ends of a text

#### Scenario: A box left empty

- **WHEN** you save with the box of a variable that isn't required empty, and nothing else sets that variable
- **THEN** no value is kept for it, so the template's own default applies

### Requirement: Keep every digit of a number

The page MUST show and save a number digit for digit.

#### Scenario: A long number

- **WHEN** a value holds a long number, such as 9007199254740993
- **THEN** the page shows it and saves it without changing a digit

### Requirement: Refuse a bad value where you typed it

The page MUST NOT save text that isn't JSON where JSON is wanted, a value of the wrong type that openplan can check, or a required value left empty, and MUST say why under the box, text that isn't JSON before the rest.

#### Scenario: Text that isn't JSON

- **WHEN** you save with something that isn't JSON in a box that takes JSON
- **THEN** the page says so under that box, and nothing is saved

#### Scenario: A value of the wrong type

- **WHEN** you save a value that openplan can tell isn't of its variable's type, such as a word for a number, and no box holds text that should be JSON and isn't
- **THEN** the reason is under its box, and nothing is saved

#### Scenario: A required value left empty

- **WHEN** you save with the box of a required variable empty, and no box holds text that should be JSON and isn't
- **THEN** the page says under it that it is required, and nothing is saved

### Requirement: Never take a sensitive value

The page MUST have no box for a sensitive variable, and MUST say where its value goes instead.

#### Scenario: Someone who manages the stack's access

- **WHEN** a variable is sensitive, and you manage the stack's access
- **THEN** it has no box, and its row names the secret to add and leads to the template's Environment, where you add it

#### Scenario: Someone who may not add secrets

- **WHEN** a variable is sensitive, and you don't manage the stack's access
- **THEN** it has no box, and its row names the secret and says that an owner sets it in the template's Environment

### Requirement: Say why nothing can be changed

When the page knows that the values can't be changed, it MUST lock the boxes and Save variables, and say why.

#### Scenario: Someone who may only look

- **WHEN** you can see the stack but not operate it
- **THEN** the boxes and Save variables are locked, and the page says that editing needs operator access

#### Scenario: A run is going

- **WHEN** you may operate the stack, and the page knows that a plan or an apply of the template is going
- **THEN** the boxes and Save variables are locked, and the page says which run to wait for

#### Scenario: A plan waits

- **WHEN** you may operate the stack, and the page knows that a plan to apply waits for approval
- **THEN** the boxes and Save variables are locked, and the page says which run to apply or discard first

#### Scenario: The plan of a destroy

- **WHEN** you may operate the stack, the page knows that the plan to destroy the template is going or waits for approval, and no destroy of it stopped partway before
- **THEN** the boxes and Save variables are locked, and the page names the run that is in the way

#### Scenario: A destroy is under way

- **WHEN** you may operate the stack, and what the template made is being destroyed
- **THEN** the boxes and Save variables are locked, and the page says that a destroy is in progress

#### Scenario: A destroy that stopped partway

- **WHEN** you may operate the stack, and the template's destroy stopped partway
- **THEN** the boxes and Save variables are locked, and the page says that a template whose destroy failed can't be changed

### Requirement: Change nothing in the cloud by saving

Saving MUST start no run. Once the page has read the stack again, the template's state MUST NOT say applied while a value you saved hasn't been applied.

#### Scenario: After a save

- **WHEN** you save a change
- **THEN** no run is started

#### Scenario: The state after a save

- **WHEN** the template's state says applied, you save another value, and the page can read the stack again
- **THEN** the state says changed, without a reload

## Why These Decisions

**A value of the wrong type is refused only when openplan can check it** (owner, 2027-01-01): it can't read every type, and checking in full what stands for an `any` inside a list, set or map would make saving a long one slow. The plan says what is wrong with the rest.
