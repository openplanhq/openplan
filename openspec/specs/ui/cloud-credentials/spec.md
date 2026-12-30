# Cloud credentials

## Purpose

Say how runs sign in to AWS, and let those who manage a stack's access set that up without writing AWS's access rules (IAM) by hand. A stack's page is `/stacks/<id>/cloud-credentials`, and what is connected there covers every template on the stack. A template's is the Cloud credentials tab of an installed template, `/stacks/<id>/templates/<id>/cloud-credentials`, and covers that template alone. Anyone who can see the stack can open both, and only those who manage its access, its owners and platform admins, can change anything there.

A connection is started here and finished in AWS, which makes two roles for it, one for plans and one for applies. Until someone says that AWS has made them, the connection waits, and the stack or the template isn't connected. An Environment can sign runs in too, with an AWS access key (a key, below) or with roles someone set there by hand. It can also hold a switch that turns signing in to AWS on or off.

## Requirements

### Requirement: Show what runs sign in with

The page MUST show the connection to AWS, what its roles may do and whose runs use it, and MUST NOT say that nothing is connected before it knows.

#### Scenario: A stack that is connected

- **WHEN** a stack is connected
- **THEN** its page shows the AWS account, the role plans use and the role applies use, each with its policies, that every template in the stack signs in with them, and who connected it and when

#### Scenario: A stack that isn't connected

- **WHEN** a stack has no connection, not even one that waits, and its Environment doesn't sign runs in with roles set by hand
- **THEN** its page says that the stack isn't connected, and offers Connect AWS to those who manage its access

#### Scenario: Still loading

- **WHEN** the connection is still loading
- **THEN** the page says that it is loading

#### Scenario: The connection can't be loaded

- **WHEN** the connection can't be loaded because of a fault, while openplan is otherwise up
- **THEN** the page says so, rather than that nothing is connected, and offers Retry

### Requirement: Say what signs each template in

While a stack is connected, and its Environment and its templates' have loaded, its page MUST tell those who manage its access what the plans and the applies of each of its templates sign in with.

#### Scenario: Each template

- **WHEN** a stack is connected and has templates
- **THEN** each template is listed with what its plans and its applies sign in with, whether that is this connection, one of its own, or a role or a key in an Environment, and with the account where openplan can tell which

#### Scenario: More than one thing could sign it in

- **WHEN** several things could sign a template in
- **THEN** the page names the one that wins: a key in either Environment, then a role in the template's Environment, then the template's own connection, then a role in the stack's Environment, then the stack's connection

#### Scenario: One role for both, set on the template

- **WHEN** neither Environment has a key, a template's Environment names one role for both plans and applies, and the stack's names a role for plans alone, for applies alone, or one for each
- **THEN** the page names the template's role for both

#### Scenario: A role for plans or applies alone

- **WHEN** neither Environment has a key, a template isn't connected on its own, its Environment names a role for plans alone, or for applies alone, and the stack's names one role for both
- **THEN** the page names the template's role for that one, and the stack's for the other

#### Scenario: Two roles in one Environment

- **WHEN** neither Environment has a key, and a template's Environment names one role for both plans and applies, and another for plans alone, or for applies alone
- **THEN** the page names the one for plans or applies alone for that one, and the one for both for the other

#### Scenario: Signing in is turned off

- **WHEN** a variable in an Environment turns signing in off for a template, and neither Environment has a key
- **THEN** the page says that the template doesn't sign in

#### Scenario: Signing in would fail

- **WHEN** the switch that a template's runs get is a variable set to neither true nor false, or they would sign in with a connection whose roles don't trust the audience that an Environment has them ask for
- **THEN** the page says that the template can't sign in

#### Scenario: Something set on another page

- **WHEN** a template signs in with its own connection, or with a role or a key in an Environment
- **THEN** its line leads to the page where that is set

#### Scenario: The templates' connections are still loading

- **WHEN** the connections of the stack's templates are still loading
- **THEN** each template's line says that it is loading

#### Scenario: The templates' connections can't be loaded

- **WHEN** the connections of the stack's templates can't be loaded
- **THEN** each template's line says so, unless a key signs that template in whatever its connection is

### Requirement: Start from the least access

The form that connects AWS MUST let plans only read unless you choose otherwise, and MUST make you choose what applies may do.

#### Scenario: Opening the form

- **WHEN** you choose Connect AWS
- **THEN** plans may read everything and nothing more, and nothing is chosen for applies

#### Scenario: What there is to choose from

- **WHEN** you open the form
- **THEN** plans can read everything or do what your own policies allow, and applies can change everything but IAM, change everything, or do what your own policies allow

#### Scenario: Nothing chosen for applies

- **WHEN** you go on without choosing what applies can do
- **THEN** the form asks you to pick, and nothing is started

#### Scenario: Your own policies

- **WHEN** you choose to use your own policies, for plans or for applies
- **THEN** that role gets the policies you list, one to a line

#### Scenario: A line that isn't a policy

- **WHEN** a line you list isn't an IAM policy
- **THEN** the form says which line it is

### Requirement: Set AWS up without writing IAM

The page MUST say what AWS will create, open AWS with everything filled in, and say what to do there.

#### Scenario: What AWS will create

- **WHEN** you fill in the form
- **THEN** it lists what AWS will create before you open AWS: openplan's identity provider (the entry that makes an AWS account trust openplan), unless the form marks openplan as already registered there, and the two roles, each with its policies

#### Scenario: An account that was connected before

- **WHEN** you type an account where a connection was confirmed before, even one that is disconnected since
- **THEN** the form marks openplan as already registered there, and leaves its identity provider out of what AWS will create

#### Scenario: Roles already set by hand

- **WHEN** you open the form, and roles set by hand in an Environment already sign the runs in
- **THEN** the form marks openplan as already registered

#### Scenario: Saying that openplan isn't registered

- **WHEN** you untick that openplan is already registered
- **THEN** its identity provider is back in what AWS will create

#### Scenario: What AWS has to reach

- **WHEN** you open the form
- **THEN** it says that AWS fetches openplan's keys from openplan's address, which has to be reachable from the internet

#### Scenario: Opening AWS

- **WHEN** you fill in the form and choose Open AWS to create the roles
- **THEN** AWS's page opens in a new tab with the account, the roles and their policies filled in

#### Scenario: What you do in AWS

- **WHEN** you started a connection, and it waits
- **THEN** the page says step by step what to do: check that AWS shows the right account, create the roles there, wait until AWS has finished, then come back and say so

#### Scenario: An account ID that is missing or wrong

- **WHEN** you leave the account ID out, or it isn't 12 digits
- **THEN** the form says so at its box, and AWS isn't opened

#### Scenario: The browser blocks AWS

- **WHEN** the browser keeps the new tab from opening
- **THEN** the page says so, and offers to open AWS from there

### Requirement: Lead to setting AWS up yourself

Where the page says that AWS isn't connected, it MUST also lead those who manage the stack's access to how to set AWS up without the form.

#### Scenario: Setting it up yourself

- **WHEN** a stack's page says that the stack isn't connected, or a template's tab that the template isn't, and you manage the stack's access
- **THEN** it leads to how to set AWS up yourself, with Terraform or the command line

### Requirement: Let someone else finish in AWS

The page MUST let someone who may not create roles in AWS hand that step to someone who may.

#### Scenario: Copying the link

- **WHEN** you choose Copy link, in the form once it is filled in or while the connection waits
- **THEN** the address of AWS's filled-in page is copied, to send to them

#### Scenario: The link can't be copied

- **WHEN** the browser refuses to copy the link
- **THEN** the page says so, and to copy the address of Open AWS instead

### Requirement: Wait until someone says the roles are created

The page MUST NOT call a stack or a template connected, and no run may sign in with the connection, until someone says that AWS has created its roles.

#### Scenario: Nobody has said so yet

- **WHEN** a connection was started, and nobody has said that the roles are created
- **THEN** the page it was started on says who is finishing it in AWS, and when it was started

#### Scenario: Runs in the meantime

- **WHEN** a run starts while its connection still waits
- **THEN** it doesn't sign in with that connection

#### Scenario: Saying they are created

- **WHEN** you choose "The roles are created"
- **THEN** the page shows it as connected, with its roles, and runs may sign in with them from then on

#### Scenario: Someone else says so

- **WHEN** someone else says that the roles are created while you have the page open
- **THEN** the page shows it as connected within about 5 seconds, without a reload

#### Scenario: Cancelling

- **WHEN** you cancel a connection that waits, whoever started it
- **THEN** it is gone at once, and nothing is asked first

### Requirement: Keep what someone else did first

When someone else was quicker, the page MUST keep what they did, say so, and show how things are now.

#### Scenario: Someone connected it before you

- **WHEN** you start a connection where someone else has connected AWS meanwhile
- **THEN** the page says who did and that nothing was started, and shows their connection

#### Scenario: Someone confirmed it before you cancelled

- **WHEN** you cancel a connection, and someone else has said meanwhile that its roles are created
- **THEN** it stays connected, and the page says who confirmed it and that nothing was removed

#### Scenario: Someone cancelled it before you confirmed

- **WHEN** you say that the roles are created, and someone else has cancelled the connection meanwhile
- **THEN** the page says that it was cancelled and nothing was confirmed, and no longer shows it

### Requirement: Say what to do when AWS refuses

While a connection waits, the page MUST say what AWS shows when creating the roles fails, and what to do about it.

#### Scenario: It failed in AWS

- **WHEN** you open "It failed in AWS"
- **THEN** it lists what AWS shows when you are signed in to another account, when the stack AWS makes for the roles failed and kept its name, and when you may not create roles, each with what to do

#### Scenario: openplan was registered there already

- **WHEN** AWS refuses because openplan is already registered in the account
- **THEN** "It failed in AWS" offers to open AWS again without registering openplan

#### Scenario: Until you ask

- **WHEN** a connection waits, and you haven't opened "It failed in AWS"
- **THEN** what is in it stays closed

### Requirement: Say what wins over the connection

Once an Environment has loaded, the page MUST tell those who manage the stack's access what in it runs use ahead of the connection, and what in it keeps them from signing in with it, both in the form that connects AWS and while AWS is connected.

#### Scenario: Before you connect

- **WHEN** you open the form, and an Environment has something that would win over the connection: a key, a role, or a variable that turns signing in off
- **THEN** the form names it, and says that runs use it ahead of the connection's roles, or that they don't sign in with them

#### Scenario: A key or a role in the Environment

- **WHEN** a stack is connected, and its Environment sets an AWS key or a role
- **THEN** its page names what is set, and says that runs use it ahead of the connection's roles while it is there

#### Scenario: Signing in turned off by the Environment

- **WHEN** a stack is connected, and a variable in its Environment turns signing in to AWS off
- **THEN** its page says that runs don't sign in with the connection's roles

#### Scenario: A switch kept as a secret

- **WHEN** a stack is connected, and its Environment keeps the switch as a secret
- **THEN** its page says that runs sign in with the connection's roles only if it is true

#### Scenario: A setting that breaks signing in

- **WHEN** a stack is connected, and a variable in its Environment sets the switch to neither true nor false, or asks AWS for an audience the roles don't trust
- **THEN** its page names what is set, and says that runs fail or can't sign in with the connection's roles

#### Scenario: On a template

- **WHEN** a template's tab shows a connection that is connected, and a key or a role in the template's Environment, or in its stack's, wins over it
- **THEN** the tab says which Environment sets it, and that runs use it ahead of the connection's roles

#### Scenario: Signing in turned off on a template

- **WHEN** a template's tab shows a connection that is connected, and a variable in the template's Environment turns signing in to AWS off
- **THEN** the tab says that runs don't sign in with the connection's roles

#### Scenario: An Environment that can't be loaded

- **WHEN** an Environment can't be loaded
- **THEN** the connection shows all the same

### Requirement: Show roles set by hand

Where nothing is connected, no connection waits and the Environment has loaded, the page MUST show those who manage the stack's access the roles set by hand that sign runs in.

#### Scenario: Roles set by hand on a stack

- **WHEN** a stack has no connection, not even one that waits, and its Environment signs runs in with roles set by hand
- **THEN** its page shows those roles, and says that they win over a connection until you remove them from the Environment

#### Scenario: Roles set by hand on a template

- **WHEN** a template has no connection of its own, its stack isn't connected, and the roles that sign its runs in are set by hand in its own Environment
- **THEN** the template's tab shows those roles, and says that they win over a connection until you remove them from there

#### Scenario: Roles set by hand, seen from a template

- **WHEN** a template has no connection of its own, its stack isn't connected, and the roles that sign its runs in are set by hand in the stack's Environment
- **THEN** the template's tab says that the template signs in with roles set by hand in the stack's Environment

#### Scenario: Roles set by hand in both

- **WHEN** a template has no connection of its own, its stack isn't connected, and of the roles that sign its plans and its applies in, one is set by hand in its own Environment and the other in the stack's
- **THEN** the template's tab shows both roles, and says that they are set by hand in both Environments

### Requirement: Say what disconnecting does

Before you disconnect AWS, the page MUST say what runs do next, and what stays in AWS.

#### Scenario: Disconnecting a stack

- **WHEN** the page asks whether to disconnect a stack
- **THEN** it says that runs stop signing in with these roles, that the roles stay in AWS until you delete them there, and that openplan's identity provider stays even then

#### Scenario: Disconnecting a template on a connected stack

- **WHEN** a tab asks whether to disconnect a template, and the template's stack is connected
- **THEN** it says that runs go back to the stack's roles

#### Scenario: Once a stack is disconnected

- **WHEN** you confirm, and the stack's Environment doesn't sign runs in with roles set by hand
- **THEN** the page says that the stack isn't connected

#### Scenario: Once a template is disconnected

- **WHEN** you confirm on a template, and its stack is connected
- **THEN** the tab shows the stack's connection

### Requirement: Let a template have a connection of its own

Unless an Environment says otherwise, a template MUST sign in with its stack's connection until one of its own is connected. When the connection its tab shows is connected, the tab MUST say whether it is the stack's or the template's own.

#### Scenario: A template with none of its own

- **WHEN** a stack is connected, and a template has no connection of its own
- **THEN** the template's tab shows the stack's connection, and leads to the stack's page

#### Scenario: A template with its own

- **WHEN** a template is connected on its own
- **THEN** its tab says that only this template signs in with that connection, and its runs use it over the stack's

#### Scenario: Connecting one template

- **WHEN** you connect AWS from a template's tab
- **THEN** the connection is for that template alone

#### Scenario: Starting from a connected stack

- **WHEN** you connect a template separately while its stack is connected
- **THEN** the form starts with the stack's account, and openplan marked as already registered there

#### Scenario: Nothing is connected

- **WHEN** neither a template nor its stack has a connection, not even one that waits, no Environment signs the template's runs in with roles set by hand, and you manage the stack's access
- **THEN** its tab offers first to connect every template, on the stack's page, then only this one

#### Scenario: The stack's connection still waits

- **WHEN** a template has no connection of its own, its stack's still waits, and no Environment signs the template's runs in with roles set by hand
- **THEN** the tab says who is finishing it in AWS, and leads to the stack's page

### Requirement: Tell those who can't change it whom to ask

The page MUST show the connection to everyone who can see the stack, and MUST offer nothing to those who can't change it.

#### Scenario: Someone who may only look

- **WHEN** you can see the stack but don't manage its access, and it is connected
- **THEN** the page and its templates' tabs show the connection, with nothing to change it

#### Scenario: Someone who may only look, while it waits

- **WHEN** you can see the stack but don't manage its access, and its connection waits
- **THEN** its page says who is finishing in AWS, and that runs use the roles only once they are created, with nothing to press

#### Scenario: Nothing connected, and you may only look

- **WHEN** there is no connection, not even one that waits, and you don't manage the stack's access
- **THEN** the page and its templates' tabs say that someone who manages the stack's credentials can connect it, and offer nothing to do it with

#### Scenario: What only those who manage access are told

- **WHEN** you don't manage the stack's access
- **THEN** the page says nothing of what an Environment sets, and lists only connections as what templates sign in with, even where a key or a role in an Environment wins

## Why These Decisions

**A template's own role wins over its stack's** (owner, 2026-12-30), even one role for both against a role for plans or applies alone.

**Where you start decides whom a connection covers** (owner, 2026-12-08): the stack's page connects every template, a template's tab only that one.

**openplan never removes or changes the credentials you put in an Environment yourself** (owner, 2026-12-08): that isn't openplan's to do.

**What to do when it failed in AWS stays folded away until you ask** (owner, 2026-12-11).

**Cancelling a connection that waits asks nothing, even when someone else started it** (owner, 2026-12-11).

**Someone who may only look is told nothing of an Environment** (owner, 2026-12-11): they can't open it.
