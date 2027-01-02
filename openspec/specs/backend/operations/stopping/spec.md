# Stopping

## Purpose

What happens to the requests the api is serving when it is asked to stop: how long they get to finish, and what it says when they don't. How the api is asked to stop, and what else it winds down, is not covered here.

## Requirements

### Requirement: Answer the requests in flight before stopping

When asked to stop, the api MUST answer the requests it is serving before it closes what they use, and MUST wait no longer than 5 seconds for them.

#### Scenario: A request is in flight

- **WHEN** the api is asked to stop while it is serving a request
- **THEN** that request is answered before the api stops

#### Scenario: A scrape is in flight

- **WHEN** the api is asked to stop while it is answering a metrics scrape
- **THEN** the scrape gets the pool's numbers before the api stops

#### Scenario: A request outlasts the wait

- **WHEN** a request is still being served 5 seconds after the api was asked to stop
- **THEN** the api stops anyway, and its log says it stopped with requests still in flight

## Why These Decisions

**Five seconds, then stop anyway** (in the code before this spec; written down by the agent, 2027-01-02): well inside the 10 seconds Compose and the 30 Kubernetes give a container before killing it, so the wait ends on openplan's terms, with a line in the log, and not on the runtime's.
