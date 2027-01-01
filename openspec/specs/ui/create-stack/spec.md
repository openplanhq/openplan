# Create stack

## Purpose

Make a stack from a name, with a slug and tags if you want them, and put you in it. A slug is a stack's short name, in small letters, digits and hyphens, which openplan makes from its name unless you give another. A tag is a key and a value, such as "env" and "production". The page is `/stacks/new`, open to platform editors and admins.

## Requirements

### Requirement: Need only a name

The page MUST NOT need anything but a name.

#### Scenario: What it asks for

- **WHEN** the page opens
- **THEN** it has Name, Slug and Tags, and Name is the only one you have to fill in

#### Scenario: No name yet

- **WHEN** the name is empty, or only spaces
- **THEN** the stack can't be created

#### Scenario: Spaces around a name

- **WHEN** you create a stack whose name has spaces before or after it
- **THEN** the stack is named without them

### Requirement: Let you choose the slug

The page MUST let you give the stack a slug, and show the one it gets if you don't.

#### Scenario: The slug you will get

- **WHEN** you type a name and leave Slug empty
- **THEN** Slug shows in grey the slug the name gives, such as "payments-production" for "Payments production"

#### Scenario: No slug of your own

- **WHEN** you create a stack with Slug empty
- **THEN** the stack has the slug its name gives

#### Scenario: A slug of your own

- **WHEN** you give a slug as you create a stack
- **THEN** the stack has that slug, rather than the one its name gives

#### Scenario: Spaces around a slug

- **WHEN** you give a slug with spaces before or after it
- **THEN** the stack has it without them

### Requirement: Let you tag the stack

The page MUST let you give the stack any number of tags.

#### Scenario: No tags yet

- **WHEN** the page opens
- **THEN** there is no tag to fill in, only Add tag

#### Scenario: Adding a tag

- **WHEN** you choose Add tag
- **THEN** an empty key and value appear under the tags already there, and you are in the key

#### Scenario: Tags

- **WHEN** you give tags as you create a stack
- **THEN** the stack's page shows them

#### Scenario: Pressing Enter in a tag

- **WHEN** you press Enter in a tag's key or value
- **THEN** no stack is created: from a key you go to its value, and from a value to the key of a new tag, unless this one is still empty

#### Scenario: Removing a tag

- **WHEN** you remove a tag
- **THEN** the others stay as you typed them, and the focus is on Add tag

#### Scenario: A tag left empty

- **WHEN** you create a stack with a tag whose key and value are both empty
- **THEN** the stack is created without it

#### Scenario: A key with no value

- **WHEN** you create a stack with a tag that has a key and no value
- **THEN** the stack has that tag, with an empty value

#### Scenario: Spaces around a tag

- **WHEN** you give a key or a value with spaces before or after it
- **THEN** the stack has it without them

### Requirement: Say why a name is refused

The page MUST say under Name why openplan refuses a name.

#### Scenario: A name openplan refuses

- **WHEN** openplan refuses the name
- **THEN** the reason is under Name, and nowhere else

#### Scenario: A name too close to another stack's

- **WHEN** you give no slug, and the name gives the same slug as another stack's, as "Prod" and "prod" do
- **THEN** it is refused, and the reason is under Name, and says to choose another name or give a slug

#### Scenario: Changing a refused name

- **WHEN** you change a name that was refused
- **THEN** the reason goes

#### Scenario: Giving a slug instead

- **WHEN** a name was refused for the slug it gives, and you type a slug
- **THEN** the reason goes, and the stack can be created with that slug

### Requirement: Say why a slug is refused

The page MUST say under Slug why openplan refuses a slug, or needs one.

#### Scenario: A slug another stack has

- **WHEN** you give a slug that is another stack's
- **THEN** no stack is created, and the reason is under Slug

#### Scenario: A character a slug can't have

- **WHEN** you give a slug with anything but small letters, digits and hyphens in it, such as "payments_prod"
- **THEN** no stack is created, and what a slug may contain is under Slug

#### Scenario: A name that gives no slug

- **WHEN** you give no slug, and the name has no Latin letter or digit, as "東京" hasn't
- **THEN** no stack is created, and the page asks for a slug, under Slug

#### Scenario: Changing a refused slug

- **WHEN** you change a slug that was refused
- **THEN** the reason goes

### Requirement: Say why a tag is refused

The page MUST say under a tag why it is refused.

#### Scenario: A character a key can't have

- **WHEN** a tag's key has anything but letters, digits and - _ . / : in it, such as "cost center"
- **THEN** no stack is created, and what a key may contain is under that tag

#### Scenario: A value with no key

- **WHEN** a tag has a value and no key
- **THEN** no stack is created, and the page asks for a key, under that tag

#### Scenario: Two tags with one key

- **WHEN** two tags have the same key
- **THEN** no stack is created, and the page says so under the later one

#### Scenario: Several things wrong

- **WHEN** the slug and more than one tag have characters they can't have
- **THEN** each has its own reason, all at once

#### Scenario: Changing a refused tag

- **WHEN** you change a tag that was refused
- **THEN** its reason goes, and the others' stay

### Requirement: Put you in the new stack

Creating a stack MUST take you to it, as its owner.

#### Scenario: A stack is created

- **WHEN** the stack is created
- **THEN** you are on its page

#### Scenario: What you may do there

- **WHEN** you have created a stack
- **THEN** you own it, so you may add its first template

### Requirement: Lead back to Stacks

The page MUST lead back to Stacks for someone who doesn't want a stack after all.

#### Scenario: Leaving without a stack

- **WHEN** you are on the page
- **THEN** a link above its title leads back to Stacks

## Why These Decisions

**A tag is a key box and a value box, not one box for "env: production"** (owner, 2027-01-01): a key may have a colon in it, so one box couldn't tell where the key ends, and a mistake can be marked on the box it is in.

**The slug the name gives is shown in the empty box, rather than explained under it** (owner, 2027-01-01): it says what you will get, and needs no words.
