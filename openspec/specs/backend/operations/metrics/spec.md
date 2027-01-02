# Metrics

## Purpose

What the api tells whoever runs it about itself, in the form Prometheus reads: where it serves its metrics, what is in them, and what it does with a metrics address it can't use. The api's health probes and its log are not covered here.

## Requirements

### Requirement: Serve metrics only where asked

The api MUST serve its metrics at the address its settings name for them, in Prometheus' text format, and MUST serve none when they name no address.

#### Scenario: No address is set

- **WHEN** openplan starts with no metrics address
- **THEN** it listens on no second port

#### Scenario: An address is set

- **WHEN** the settings name a metrics address
- **THEN** `GET /metrics` there answers in Prometheus' text format, without a session, with the api's Postgres pool labelled `pool="api"`

### Requirement: Never on the public port

The api MUST NOT serve its metrics on its public address.

#### Scenario: Metrics asked of the public port

- **WHEN** anyone asks the public address for `/metrics`
- **THEN** it is not found, like any path the api doesn't serve

### Requirement: Permission checks are counted there too

The metrics MUST include what the embedded OpenFGA counts of the permission checks it answers.

#### Scenario: After a permission check

- **WHEN** a permission check has run
- **THEN** its result is counted at the metrics address

### Requirement: A metrics address that can't be used stops the start

The api MUST NOT start with a metrics address it can't serve on, and MUST say what is wrong with it.

#### Scenario: The port is taken

- **WHEN** the address can't be listened on
- **THEN** the api doesn't start, and the error names the metrics listener

#### Scenario: Not an address

- **WHEN** the setting isn't host:port or :port
- **THEN** the api refuses to start, naming the setting, before it touches anything

## Why These Decisions

**A listener of its own** (owner, 2027-01-02): so nothing in front of the api proxies it.

**No tenant, user or stack labels** (agent, 2027-01-02, in the change the owner asked for): so the series stay few whatever the install holds.

**OpenFGA's own pool collector stays off** (agent, 2027-01-02): the datastore runs on the api's pool, and the registry would refuse a second collector of the same families under another label.
