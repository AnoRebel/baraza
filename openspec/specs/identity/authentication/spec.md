## Purpose

Defines how a person proves who they are to a Baraza server, covering email and password, OAuth2 providers, and passkeys, together with the session, recovery, and account-security guarantees that protect those identities.

## Requirements

### Requirement: Supported authentication methods

The server SHALL support email-and-password, OAuth2 with an external provider, and passkey (WebAuthn) authentication. Each method MUST be independently enableable by the operator, and the server MUST refuse to start with every method disabled.

No authentication method may require a paid service; operators MUST be able to run a server offering all three without purchasing anything.

#### Scenario: Operator restricts methods

- **WHEN** an operator enables only passkeys and OAuth2
- **THEN** the sign-in interface offers only those methods
- **AND** attempts to authenticate with a password are rejected

#### Scenario: All methods disabled is refused

- **WHEN** the server starts with every authentication method disabled
- **THEN** it exits with an explanation rather than serving an unreachable instance

### Requirement: Password authentication

When password authentication is enabled, passwords SHALL be stored using a memory-hard password hashing function with per-password salts, and MUST never be stored or logged in recoverable form.

The server MUST reject passwords known to be compromised or trivially weak, and MUST NOT impose composition rules that force predictable substitutions.

#### Scenario: Password is never recoverable

- **WHEN** a password is set
- **THEN** only a salted hash is persisted
- **AND** no log, audit record, or error message contains the password

#### Scenario: Weak password is rejected at set time

- **WHEN** a user sets a password that is trivially weak or known to be compromised
- **THEN** the change is rejected with an explanation of why

#### Scenario: Failure response does not disclose account existence

- **WHEN** authentication fails
- **THEN** the response does not reveal whether the account exists

### Requirement: Passkey authentication

The server SHALL support registering and authenticating with passkeys per WebAuthn, allowing a user to enrol more than one credential and to name, list, and revoke them.

A user MUST NOT be able to remove their last remaining authentication method.

#### Scenario: Multiple passkeys per user

- **WHEN** a user enrols a second passkey
- **THEN** either passkey can be used to sign in
- **AND** both appear in the user's credential list with their names and enrolment dates

#### Scenario: Last credential cannot be removed

- **WHEN** a user attempts to remove their only remaining means of authentication
- **THEN** the removal is refused with an explanation

#### Scenario: Revoked passkey stops working

- **WHEN** a user revokes a passkey
- **THEN** subsequent authentication attempts with that credential fail

### Requirement: Multi-factor authentication

The server SHALL support an optional second factor on an account that signs in with a password. A user MUST be able to enable it for themselves, and an operator MUST be able to require it of everybody or of administrators only.

Supported factors SHALL include time-based one-time codes (TOTP), a passkey acting as a second factor, and single-use recovery codes. An emailed code MAY be offered where the operator has configured mail.

Recovery codes MUST be issued when a second factor is first enabled, MUST be single-use, and MUST be stored so that a database read does not yield working ones.

No second factor may require a paid service.

A second factor MUST NOT be requested where the first factor already proves possession of a device — signing in with a passkey alone SHALL NOT then ask for a second factor.

#### Scenario: Somebody enables a second factor

- **WHEN** a user enables TOTP
- **THEN** subsequent sign-ins with their password require a current code
- **AND** they are given recovery codes at the moment it is enabled

#### Scenario: Recovery code is single-use

- **WHEN** a user signs in with a recovery code
- **THEN** that code no longer works
- **AND** the remaining codes are unaffected

#### Scenario: Operator requires a second factor

- **WHEN** an operator requires MFA of everybody
- **THEN** a user without one is asked to enrol before they can use the server
- **AND** an existing session does not bypass the requirement

#### Scenario: A passkey is already a second factor

- **WHEN** a user with MFA enabled signs in with a passkey
- **THEN** no further factor is requested

#### Scenario: Wrong code does not disclose more than a wrong password

- **WHEN** a second factor is entered incorrectly
- **THEN** the refusal does not say whether the first factor was right

### Requirement: OAuth2 authentication

The server SHALL support authenticating through OAuth2 providers configured by the operator, including self-hostable providers, so that no external commercial account is required.

An OAuth2 identity MUST be linkable to an existing account rather than silently creating a duplicate when the verified email matches.

#### Scenario: Self-hosted provider works

- **WHEN** an operator configures a self-hosted OAuth2 provider
- **THEN** users can sign in through it without any commercial provider being configured

#### Scenario: Matching verified email links rather than duplicates

- **WHEN** a user signs in via OAuth2 with a verified email matching an existing account
- **THEN** the user is prompted to link the identity to that account rather than a second account being created

#### Scenario: Unverified email does not auto-link

- **WHEN** an OAuth2 provider asserts an email it has not verified
- **THEN** the server does not automatically link it to an existing account

### Requirement: A sign-in through a provider belongs to whoever began it

A sign-in through a provider SHALL end only in the browser or the installed application that began it. Whoever begins one holds a secret for it: a browser in a cookie of its own for each sign-in, an installed application to itself, having sent only the SHA-256 challenge of it. The server SHALL keep no more than the hash, and MUST ask for the secret when the sign-in is collected. From a browser it MUST ask for it when the provider returns as well, before the provider is asked anything. An installed application's secret is not with the browser that the provider returns to: what comes of that return goes only to the port the application named, and is of no use without the secret.

Where the server is reached over HTTPS, the browser's cookie MUST be one that the browser takes from that host alone.

A callback that matches no sign-in begun there MUST be answered as one that has expired, whatever the reason, and MUST leave the sign-in of whoever did begin it as it was.

An installed application SHALL name the port it listens at, from 1024 to 65535. The browser MUST be sent to that port on 127.0.0.1 with a code that is of use once, for a short time and with the secret, and never to another host.

No session SHALL exist, and nothing SHALL be attached to an account, before the sign-in is collected. The session SHALL record the device and address of whoever collected it. Whether the account may sign in MUST be decided at that moment.

#### Scenario: The same browser finishes

- **WHEN** the provider returns to the browser in which somebody began
- **THEN** they are signed in there

#### Scenario: Another browser does not

- **WHEN** a callback or a handle reaches a browser that did not begin that sign-in
- **THEN** it is told that the sign-in has expired, the provider is not asked about it, and the browser that began can still finish

#### Scenario: Several at once

- **WHEN** somebody begins a sign-in in each of two tabs
- **THEN** each can be finished, in any order

#### Scenario: An installed application

- **WHEN** an application begins with a port and a challenge, and the provider returns to the system browser
- **THEN** the browser is sent to that port on 127.0.0.1 with a code, and the application is signed in for the code and its secret, once

#### Scenario: Suspended meanwhile

- **WHEN** an account is suspended between the provider's answer and the collection
- **THEN** nobody is signed in to it

#### Scenario: Adding a provider to an account

- **WHEN** somebody signed in adds a provider
- **THEN** it is attached only if the account that began is the one signed in where it is collected

#### Scenario: Answering a question

- **WHEN** a sign-in leads to a question and the password given is wrong
- **THEN** the same client can answer again for as long as the question lasts, and the attempt counts and is recorded as any sign-in with a password

#### Scenario: Another address of the same server

- **WHEN** somebody begins at an address other than the server's canonical one
- **THEN** the browser begins at the canonical address, where the provider returns to, and is signed in there

### Requirement: Sessions

Authenticating SHALL establish a session bound to the authenticating device. Session credentials MUST expire, MUST be revocable individually and in bulk, and MUST be invalidated when the user's password is changed or a credential is revoked.

Users MUST be able to see their active sessions with enough context to recognise them, and end any of them.

Ending a session or an API token, for whatever reason, MUST at once close the live connections opened with it, on every node, and leave the person's others open. One that expires is closed soon after.

#### Scenario: User ends a remote session

- **WHEN** a user ends one of their active sessions
- **THEN** requests using that session's credentials are rejected immediately
- **AND** its live connection closes, while that of the session they did it from stays

#### Scenario: Password change invalidates other sessions

- **WHEN** a user changes their password
- **THEN** all other sessions for that user are invalidated

#### Scenario: Expired session is rejected

- **WHEN** a session credential is used after expiry
- **THEN** the request is rejected and the client is directed to re-authenticate

### Requirement: What an API token may read

An API token without `channel.read` MUST NOT be given what people wrote or shared in channels: not by reading a channel, nor through the account's notifications, scheduled messages and files, search or translations, nor by downloading a file that was sent. It MAY read issues, and MUST NOT be given what was said about them or the message one was made from. It MUST NOT register for push notifications. The directory's enquiries, engagements and agreements are letters, and it MUST NOT be given them either.

#### Scenario: A token that may only post

- **WHEN** a token with `channel.post` alone asks for the account's notifications, or registers for push notifications
- **THEN** it is refused, and the refusal names the permission it lacks

#### Scenario: An issue made from a message

- **WHEN** a token without `channel.read` reads or searches for an issue that was made from a message and has a discussion
- **THEN** it is given the issue, that it came from a conversation, and nothing that was said

### Requirement: What an API token may change of what was written

An API token without `channel.post` MUST NOT change or take back what its person wrote: edit or delete a message of theirs or a file on it, set when it expires, or change, send or cancel a scheduled message. A permission to moderate allows what it allows without it. Such a token MUST NOT write or answer a directory letter; a step in one whose answer is the letter itself MUST ask for `channel.read` as well.

#### Scenario: A token that may only read

- **WHEN** a token with `channel.read` alone deletes its person's message or sends their scheduled message now
- **THEN** it is refused, the refusal names `channel.post`, and nothing is changed

#### Scenario: A token that moderates

- **WHEN** a token with `message.delete.any` and without `channel.post` deletes a message
- **THEN** the message is deleted

### Requirement: How somebody signs in is theirs alone

An API token, whatever its scope and whether it is an account's or an application's, MUST NOT see or change how its person signs in: their passkeys, second factor and recovery codes, sessions, API tokens and sign-in providers. It MUST NOT ask for a change of email address, change the username, make or revoke the calendar address, set the services that translate the person's messages, or approve an application or issue or revoke its credentials. Each is refused with one plain reason. Reading the account's own profile, permissions and address stays allowed.

#### Scenario: A token that holds everything

- **WHEN** a token whose scope is every permission its account holds begins a passkey, asks for the list of sessions or creates a token
- **THEN** it is refused, and nothing is changed

### Requirement: Account recovery

The server SHALL provide account recovery that does not depend on a paid service. Recovery tokens MUST be single-use, time-limited, and invalidated once used or once a newer token is issued.

Recovery MUST NOT reveal whether an account exists for a given address.

#### Scenario: Recovery token is single-use

- **WHEN** a recovery token is used once
- **THEN** a second use of the same token is rejected

#### Scenario: Recovery does not disclose account existence

- **WHEN** recovery is requested for an address with no account
- **THEN** the response is indistinguishable from a request for an address with an account

#### Scenario: Recovery works without a paid provider

- **WHEN** an operator configures recovery using a self-hosted mail server
- **THEN** recovery functions with no commercial service configured

### Requirement: Brute-force and abuse resistance

Authentication attempts SHALL be rate-limited per account and per source, with progressive delay or lockout after repeated failures. Rate limiting MUST NOT be circumventable by varying the case or formatting of an identifier.

#### Scenario: Repeated failures are throttled

- **WHEN** repeated failed authentication attempts are made against one account
- **THEN** further attempts are progressively delayed or refused
- **AND** the events are recorded in the audit log

#### Scenario: Identifier normalisation is applied

- **WHEN** attempts vary only by letter case or equivalent formatting of the identifier
- **THEN** they count toward the same rate limit

### Requirement: First-run setup

On first start with no accounts, the server SHALL provide a bounded process for creating the initial administrator, and that process MUST become unavailable once an administrator exists.

The server MUST NOT ship with any default or well-known credential.

#### Scenario: First administrator is created once

- **WHEN** the first administrator account is created
- **THEN** the first-run setup path stops being available

#### Scenario: No default credentials exist

- **WHEN** a newly installed server is started
- **THEN** no account exists that can be accessed with a credential published in the documentation or source

### Requirement: Account names

A person SHALL be able to change their own display name and, under the operator's rules, their own username.

The display name MUST be freely changeable by its owner, subject to the same rules registration applies: at most 64 characters once trimmed, no control characters, no invisible formatting characters except the joiner inside an emoji sequence, and not a reserved name however it is punctuated. An empty display name MUST mean the username is shown.

Because the username is half of the person's address, a username change:

- MUST be allowed only while the operator permits changes (on by default), and no sooner than the operator's interval after the person's previous change (30 days by default);
- MUST be confirmed by the account's current password, or, for an account without one, by a session begun within the last 15 minutes, and MUST be refused to API tokens;
- MUST be rate limited per account, counting failed confirmations;
- MUST NOT take a name another account holds, a reserved name, or a name another account gave up within the operator's holding period (90 days by default) — and registration MUST refuse a held name in the same way;
- MUST keep the old name resolving to the person wherever a username is looked up — profile links, saved filters, signing in — until another account takes it;
- MUST be refused while the person is a member of any room another server takes part in, because peers know people by address and the federation protocol cannot carry a rename;
- MUST be recorded in the audit log with both names, and administrators MUST be able to see the names an account held before.

Messages already sent MUST keep the address they were signed under, and the client MUST still treat them as the person's own.

#### Scenario: Display name changes at once

- **WHEN** a person sets a new display name
- **THEN** it is shown wherever their display name is shown from the next fetch

#### Scenario: Deceptive display name is refused

- **WHEN** a person sets a display name containing a right-to-left override, or spelling a reserved name
- **THEN** it is refused with the reason, at registration as at a change

#### Scenario: Username change needs proof

- **WHEN** a person asks to change their username without their current password, or with an API token
- **THEN** it is refused and nothing changes

#### Scenario: Old name is held for its owner

- **WHEN** a person changes their username
- **THEN** nobody else may register or take the old name during the holding period
- **AND** links to the old name resolve to the person

#### Scenario: Changes are paced

- **WHEN** a person changes their username again before the interval has passed
- **THEN** it is refused with the date it becomes possible

#### Scenario: Federated membership blocks a rename

- **WHEN** a person in a room shared with another server asks to change their username
- **THEN** it is refused with an explanation of why and what to do

#### Scenario: Renames are on the record

- **WHEN** a username changes
- **THEN** the audit log records the previous and new names
- **AND** administrators see the former name beside the account
