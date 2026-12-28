## MODIFIED Requirements

### Requirement: Ask only for a name

The page MUST NOT need anything but a name.

#### Scenario: What it asks for

- **WHEN** the page opens
- **THEN** Name is the only field you have to fill in

#### Scenario: No name yet

- **WHEN** the name is empty, or only spaces
- **THEN** the stack can't be created

#### Scenario: Spaces around a name

- **WHEN** you create a stack whose name has spaces before or after it
- **THEN** the stack is named without them

### Requirement: Say why a name is refused

The page MUST say under Name why openplan refuses a name.

#### Scenario: A name openplan refuses

- **WHEN** openplan refuses the name
- **THEN** the reason is under Name, and nowhere else

#### Scenario: A name too close to another stack's

- **WHEN** you give no slug, and the name gives the same slug as another stack's (a slug is the short form openplan makes of a name, in small letters, digits and hyphens), as "Prod" and "prod" do
- **THEN** it is refused, and the reason is under Name

#### Scenario: Changing a refused name

- **WHEN** you change a name that was refused
- **THEN** the reason goes

## ADDED Requirements

### Requirement: Set a slug and tags

The page MUST let you give a stack a slug and tags, and need neither.

#### Scenario: A slug of your own

- **WHEN** you give a slug as you create a stack
- **THEN** the stack has that slug, rather than the one its name gives

#### Scenario: Tags

- **WHEN** you give tags as you create a stack
- **THEN** the stack's page shows them
