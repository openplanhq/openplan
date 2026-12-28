# Create stack

## Purpose

Make a stack from a name, and put you in it. The page is `/stacks/new`, open to platform editors and admins.

## Requirements

### Requirement: Ask only for a name

The page MUST ask for a name, and for nothing else.

#### Scenario: What it asks for

- **WHEN** the page opens
- **THEN** Name is its only field

#### Scenario: No name yet

- **WHEN** the name is empty, or only spaces
- **THEN** the stack can't be created

#### Scenario: Spaces around a name

- **WHEN** you create a stack whose name has spaces before or after it
- **THEN** the stack is named without them

### Requirement: Put you in the new stack

Creating a stack MUST take you to it, as its owner.

#### Scenario: A stack is created

- **WHEN** the stack is created
- **THEN** you are on its page

#### Scenario: What you may do there

- **WHEN** you have created a stack
- **THEN** you own it, so you may add its first template

### Requirement: Say why a name is refused

The page MUST say under Name why openplan refuses a name.

#### Scenario: A name openplan refuses

- **WHEN** openplan refuses the name
- **THEN** the reason is under Name, and nowhere else

#### Scenario: A name too close to another stack's

- **WHEN** the name gives the same slug as another stack's (a slug is the short form openplan makes of a name, in small letters, digits and hyphens), as "Prod" and "prod" do
- **THEN** it is refused, and the reason is under Name

#### Scenario: Changing a refused name

- **WHEN** you change a name that was refused
- **THEN** the reason goes

### Requirement: Lead back to Stacks

The page MUST lead back to Stacks for someone who doesn't want a stack after all.

#### Scenario: Leaving without a stack

- **WHEN** you are on the page
- **THEN** a link above its title leads back to Stacks
