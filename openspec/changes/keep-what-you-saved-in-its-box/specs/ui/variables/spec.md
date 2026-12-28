## ADDED Requirements

### Requirement: Keep what you saved in its box

After a save, the page MUST go on showing the value you saved.

#### Scenario: While the stack is read again

- **WHEN** your change is saved, and the page is still reading the stack again
- **THEN** the box holds what you saved

#### Scenario: The stack can't be read again

- **WHEN** your change is saved, and the page can't read the stack again
- **THEN** the box still holds what you saved, and the page says that what it shows may be out of date
