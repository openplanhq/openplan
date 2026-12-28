## MODIFIED Requirements

### Requirement: Offer the revisions it can move to

Unless a destroy, a run or a plan is in the way, the page MUST offer every other revision of the template, say which is which, and propose the latest when the template isn't on it.

#### Scenario: What you can choose from

- **WHEN** you open the list of revisions
- **THEN** every commit synced into the template is there, whatever its branch, newest first by when it was first synced

#### Scenario: Telling the revisions apart

- **WHEN** you open the list of revisions
- **THEN** each has its commit's subject line if there is one, the branch or tag it came from, its commit, and when it was first synced

#### Scenario: Which is the latest

- **WHEN** another branch has a newer revision than the template's latest
- **THEN** the template's latest is marked latest in the list, and the newer one isn't

#### Scenario: The revision it is on

- **WHEN** you open the list of revisions
- **THEN** the one the template is set to is marked current, and can't be picked

#### Scenario: Not on the latest

- **WHEN** Change revision has loaded, the template isn't being destroyed or left half destroyed, no run of it is going or waits for approval, and its latest revision isn't the one it is on
- **THEN** the latest is picked for you, even when another branch has a newer one

#### Scenario: Already on the latest

- **WHEN** Change revision has loaded, the template isn't being destroyed or left half destroyed, no run of it is going or waits for approval, and it is on its latest revision, with others to move to
- **THEN** none is picked for you, and nothing can be changed until you pick one

#### Scenario: Nothing to move to

- **WHEN** Change revision has loaded, the template isn't being destroyed or left half destroyed, no run of it is going or waits for approval, and it has no other revision
- **THEN** the page says that there is none, in place of the list

## ADDED Requirements

### Requirement: Say first that a run is in the way

The page MUST say why the revision can't be changed now, instead of offering the form, while a run is going or a plan waits.

#### Scenario: A run is going

- **WHEN** you open the page while a run of the template is going
- **THEN** it says which run to wait for, and offers no form

#### Scenario: A plan waits

- **WHEN** you open the page while a plan of the template waits for approval
- **THEN** it says which run to apply or discard first, and offers no form
