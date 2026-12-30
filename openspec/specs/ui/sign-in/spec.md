# Sign in

## Purpose

Get someone in through the identity provider (the service that checks who people are, by itself or with an account such as GitHub's), and back to the page they wanted. The page is `/signin`, open to anyone. How long a session lasts is in [Signing in and sessions](../../backend/auth/sign-in-and-sessions/spec.md).

## Requirements

### Requirement: Hand people to the identity provider

The page MUST let people in through the identity provider alone. It MUST NOT ask for a password, or for anything else.

#### Scenario: What it asks for

- **WHEN** the page offers Sign in
- **THEN** there is nothing to type

#### Scenario: Choosing Sign in

- **WHEN** you choose Sign in
- **THEN** you are at the identity provider, to sign in there

#### Scenario: Landing on the page

- **WHEN** the page opens
- **THEN** it never goes to the identity provider by itself

### Requirement: Bring people back to where they were headed

A sign-in that goes through at the first try MUST lead to the page someone was headed for.

#### Scenario: A page opened without a session

- **WHEN** you open a page without being signed in, and then sign in at the first try
- **THEN** you land on that page

#### Scenario: A session that ended

- **WHEN** your session has ended, and you go on using a page
- **THEN** you are asked to sign in, and signing in brings you back to that page

#### Scenario: A session about to end

- **WHEN** you are using openplan, have nothing unsaved, and a minute is left until your session ends for good, at a set time after you signed in
- **THEN** you are asked to sign in, and signing in brings you back to that page

#### Scenario: No page asked for

- **WHEN** you sign in without having asked for a page
- **THEN** you land on Stacks

### Requirement: Never lead out of openplan

Signing in MUST NOT lead anywhere but a page of openplan.

#### Scenario: A way back that isn't a page

- **WHEN** the address of the page names another site, or openplan's API, as where to go next
- **THEN** it is ignored, and signing in lands you on Stacks

### Requirement: Stay out of the way of someone signed in

The page MUST take someone who is signed in straight to where they were headed, unless their session has a minute left or less.

#### Scenario: Already signed in

- **WHEN** you open the page with a session that has more than a minute left
- **THEN** you are taken to the page you were headed for, or to Stacks, and Back doesn't lead to Sign in

#### Scenario: A session in its last minute

- **WHEN** you open the page with a session that has a minute left or less
- **THEN** it offers Sign in

#### Scenario: Signed in from another tab

- **WHEN** you signed in from another tab, and come back to this one
- **THEN** it takes you in

### Requirement: Find out first

The page MUST NOT offer Sign in before it has asked whether you are signed in.

#### Scenario: Still finding out

- **WHEN** openplan hasn't said yet whether you have a session
- **THEN** the page is blank

#### Scenario: openplan can't say

- **WHEN** openplan fails to say whether you have a session
- **THEN** the page offers Sign in

### Requirement: Say when signing in doesn't work

When signing in fails, openplan MUST say so and offer a way on, instead of sending someone round again.

#### Scenario: Three sign-ins that didn't last

- **WHEN** you have chosen Sign in three times in a row from one tab, are still signed out, and your browser keeps what openplan stores for that tab
- **THEN** openplan says that your browser didn't keep you signed in, that blocked cookies cause this, and what to do about it

#### Scenario: Trying again after that

- **WHEN** you choose Try again there
- **THEN** you can sign in again, and get three more tries

#### Scenario: A sign-in the identity provider doesn't complete

- **WHEN** you come back from the identity provider without a sign-in openplan accepts
- **THEN** a page says the sign-in couldn't be completed, and offers Try again

#### Scenario: Any other page when openplan can't say who you are

- **WHEN** you open any other page, and openplan fails to say whether you have a session
- **THEN** it says "Authentication failed", and offers Retry, which asks again without sending you to sign in

## Why These Decisions

**Someone already signed in goes straight in** (owner, 2026-12-27): signing in again would be for nothing, and would end the session they have. The last minute of a session is the exception, because openplan sends people here then to sign in again, and sending them back would go round in circles.
