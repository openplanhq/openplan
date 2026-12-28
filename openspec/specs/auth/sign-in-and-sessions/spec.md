# Signing in and sessions

## Purpose

How people get into openplan and how long they stay in: the server's sessions, whatever page they are on. What they may do once in is not here.

## Requirements

### Requirement: The identity provider is the only way in

The system MUST let people in only by signing in at the identity provider.

#### Scenario: A provider token sent with a request

- **WHEN** a request carries a token from the provider and no session
- **THEN** it is refused

#### Scenario: A sign-in the provider didn't confirm

- **WHEN** a browser comes back with an answer that isn't the provider's, or isn't for the sign-in it started
- **THEN** it gets no session

### Requirement: Everything needs a session

The system MUST refuse a request that has no usable session, whichever way it is unusable. The few that need none, such as signing in and a health check, are marked in `docs/openapi.yaml`.

#### Scenario: No session

- **WHEN** a request's session is missing, unknown, ended or idle for too long
- **THEN** it is refused, and the person is asked to sign in

#### Scenario: What needs no session

- **WHEN** a request marked as needing no session comes without one
- **THEN** it isn't refused for that

### Requirement: Take no roles from the provider

The system MUST NOT take roles or groups from the provider's token. Roles live only in openplan.

#### Scenario: A token that claims roles

- **WHEN** someone signs in with a token that claims roles and groups
- **THEN** they get no role from it

#### Scenario: Someone new

- **WHEN** someone signs in for the first time
- **THEN** they have a session, and see no stacks until someone gives them a role

### Requirement: Know people by their provider ID

The system MUST know a person by the ID the provider gives them.

#### Scenario: A changed name or email

- **WHEN** someone signs in again with another name or email
- **THEN** they are the same person, shown with the new name and email

### Requirement: Sessions end by themselves

The system MUST end a session after a while without a request, and at a fixed time after sign-in at the latest. By default that is 1 hour, and 8 hours.

#### Scenario: Left idle

- **WHEN** a session has had no request for 1 hour
- **THEN** it has ended

#### Scenario: In use all day

- **WHEN** a session still in use is 8 hours old
- **THEN** it has ended

#### Scenario: Still in use

- **WHEN** a request comes 5 minutes or more after the last one that counted
- **THEN** the idle time starts again

#### Scenario: Requests close together

- **WHEN** a request comes less than 5 minutes after the last one that counted
- **THEN** it doesn't restart the idle time, so a session can end up to 5 minutes early

#### Scenario: Other lengths

- **WHEN** the api is started with other lengths
- **THEN** sessions last that long

### Requirement: Logging out ends the session at once

The system MUST end the session when the person logs out, for every copy of its cookie.

#### Scenario: A copied cookie

- **WHEN** the cookie is used again after its owner logged out
- **THEN** it is refused

### Requirement: One session per browser

Signing in MUST end the session that browser already had, and no other.

#### Scenario: Signing in again

- **WHEN** a browser that has a session signs in again
- **THEN** the earlier session has ended

#### Scenario: Other browsers

- **WHEN** a person signs in on one browser
- **THEN** their sessions in other browsers go on

#### Scenario: A sign-in that fails

- **WHEN** signing in fails
- **THEN** the session the browser had goes on

#### Scenario: The earlier session can't be ended

- **WHEN** ending the earlier session fails
- **THEN** the person is signed in all the same

### Requirement: The provider can end sessions

The system MUST end the sessions a signed message from the provider names.

#### Scenario: One browser's session

- **WHEN** the message names a session at the provider that a current openplan session came from
- **THEN** only that one ends

#### Scenario: A provider session openplan doesn't know

- **WHEN** the message names a person, and a session at the provider that no current openplan session is known to come from
- **THEN** that person's sessions with no known provider session end, and no others

#### Scenario: All of a person's sessions

- **WHEN** the message names only a person
- **THEN** all of that person's sessions end, and nobody else's

#### Scenario: A message that isn't the provider's

- **WHEN** the message can't be verified
- **THEN** no session ends

### Requirement: Fail closed

The system MUST refuse a request when it can't read the session.

#### Scenario: The sessions can't be read

- **WHEN** looking up a session fails
- **THEN** the request is refused as unavailable, not as signed out

#### Scenario: The encryption key was changed

- **WHEN** a session was stored under another key
- **THEN** the person has to sign in again

## Why These Decisions

**Signing in ends the browser's earlier session** (owner, 2026-12-23): two sessions for one browser meant logging out left one behind.

**The provider's message stays off for now** (owner, 2026-12-27): openplan acts on it, but the version of Dex it runs never sends one, and newer versions do so only behind a setting Dex calls experimental.
