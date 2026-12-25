## Purpose

Defines how files are attached to messages — upload, storage, retrieval, preview generation, and link unfurling — together with the safety rules that prevent attachments and previews from becoming a path to server compromise or data leakage.

## Requirements

### Requirement: Attaching files

Users SHALL be able to attach one or more files to a message, subject to operator-configured limits on file size, total message size, and permitted types.

Limits MUST be enforced by the server, and a rejected upload MUST state which limit it exceeded.

#### Scenario: Upload within limits succeeds

- **WHEN** a user attaches a file within the configured limits to a message
- **THEN** the file is stored and the message references it
- **AND** members of the conversation can retrieve the file

#### Scenario: Oversized upload is refused clearly

- **WHEN** a user attempts to upload a file exceeding the configured size limit
- **THEN** the upload is refused
- **AND** the response states the limit that was exceeded

#### Scenario: Client-side limits are not trusted

- **WHEN** a client bypasses its own validation and submits a file violating a limit
- **THEN** the server refuses it

#### Scenario: A message may be only its files

- **WHEN** a person sends one or more files with no text — in a channel, a thread, a direct or group conversation, a scheduled message, or a room another server holds
- **THEN** the message is posted with its files
- **AND** a message with neither text nor a file is still refused

### Requirement: Large files arrive reliably

Uploads SHALL be resumable: a client MUST be able to send a file in pieces, learn how much the server holds, and continue from there after an interruption rather than starting again.

Every limit that applies to a file MUST be checked against its declared size before the first piece is accepted, and checked again against what actually arrived. Pieces MUST be accepted only in order, only from the person who began the upload, and MUST NOT be retrievable as attachments. A piece MUST be small enough to pass a reverse proxy with a modest body limit, and the operator MUST be able to set its size.

#### Scenario: An interrupted upload resumes

- **WHEN** the connection drops part way through an upload
- **THEN** the client asks the server how much it holds and sends only the rest
- **AND** the stored file is identical to the one picked

#### Scenario: A limit refuses before the transfer

- **WHEN** somebody begins an upload larger than the file limit, their quota, or the space the server has left
- **THEN** the upload is refused before any piece is sent, naming the limit

#### Scenario: Somebody else's upload is out of reach

- **WHEN** a person names an upload somebody else began
- **THEN** it is reported as not existing, and nothing they send is added to it

#### Scenario: Pieces are not files

- **WHEN** anybody asks for a piece of an upload as though it were an attachment
- **THEN** nothing is served

### Requirement: Limits and quotas are the operator's to change

The largest file, the largest message, what one person's files may occupy, what the whole server's files may occupy, and the size of upload pieces SHALL be settings an operator changes while the server runs.

The server-wide and per-person limits MUST count uploads in progress at their declared size, so that many uploads at once cannot together exceed them. A person MUST be able to see their quota and how much of it they use before they pick a file.

#### Scenario: A change applies without a restart

- **WHEN** an operator lowers the largest file allowed
- **THEN** the next upload over the new limit is refused

#### Scenario: Many uploads at once cannot overrun the limit

- **WHEN** several uploads begin together whose declared sizes exceed the space left
- **THEN** those that would exceed it are refused when they begin

### Requirement: Storage backend is pluggable

Attachment storage SHALL be accessed through an interface supporting at minimum the local filesystem and any S3-compatible object store, selectable by configuration.

The default configuration MUST work with no additional service beyond the server itself, and no supported backend may require a paid licence or subscription.

#### Scenario: Default needs no extra service

- **WHEN** an operator starts a server without configuring object storage
- **THEN** attachments work using local filesystem storage

#### Scenario: Object storage is configurable

- **WHEN** an operator configures a self-hosted S3-compatible store
- **THEN** attachments are stored there without code changes

#### Scenario: Backend change does not break existing references

- **WHEN** an operator migrates storage backends following the documented procedure
- **THEN** previously uploaded attachments remain retrievable

### Requirement: Access control on retrieval

Retrieving an attachment or its preview SHALL require being a member of the conversation it is in. Being able to read a public channel without joining it MUST NOT be enough. There is one exception: the cover of an event SHALL be retrievable by whoever may see the event. A file not sent yet MUST be retrievable by its uploader alone, who must also still be a member, unless it is such a cover. Knowledge of an attachment's location MUST NOT by itself grant access.

A file on a message that was deleted, or whose time has run out, MUST be refused to everybody from that moment, other servers sharing the conversation included, as a file that does not exist. This MUST NOT wait for its bytes to be removed.

Where the server issues time-limited direct-download links, those links MUST expire and MUST be bound to the authorized user.

#### Scenario: Non-member cannot retrieve

- **WHEN** a user who is not a member of the conversation requests one of its attachments directly
- **THEN** the request is denied, even where the conversation is a public channel

#### Scenario: An event's cover is seen with the event

- **WHEN** somebody who may see an event, and is not a member of its conversation, requests its cover
- **THEN** they can retrieve it

#### Scenario: Guessed location is not sufficient

- **WHEN** an unauthorized party requests an attachment by its storage location
- **THEN** the request is denied

#### Scenario: The file of a deleted message

- **WHEN** a member, a moderator or another server requests a file whose message was deleted a moment ago
- **THEN** it is answered as a file that does not exist, whether or not its bytes are still stored

#### Scenario: Download link expires

- **WHEN** a time-limited download link is used after expiry
- **THEN** the request is denied

### Requirement: A file is its uploader's until it is sent

A file that has been uploaded and not sent, or that waits on a scheduled message, SHALL be its uploader's alone. To anybody else, administrators included, a request to open it, preview it, delete it, mark it sensitive or make it an event's cover MUST be answered as a request about a file that does not exist.

The administrators' storage list is the one exception: it counts such a file without naming it, and one that waits on no scheduled message can be removed there, as `platform/operations` says.

A file set as an event's cover SHALL be readable by whoever may see the event, whether or not it was also sent in a message.

#### Scenario: Somebody else asks for a file not sent yet

- **WHEN** a member of the conversation or an administrator requests a file its uploader has not sent
- **THEN** the answer is the one given for a file that does not exist
- **AND** the uploader can still open it

#### Scenario: Sending a scheduled message shares its file

- **WHEN** a scheduled message with a file is sent
- **THEN** the members of the conversation can open the file

### Requirement: Removed files give back their space

The bytes of a file and of its preview SHALL be removed from storage once nothing refers to them, however the file went: on its own, with its message, with an application's messages, or with a whole conversation. A removal that fails MUST be remembered and tried again, and MUST NOT keep other files from being removed. Bytes that anything else still refers to MUST be kept.

Files whose message is gone, and files nobody sent, SHALL be cleaned up in batches of limited size. A file that is sent, scheduled or made an event's cover while a clean-up or a deletion is under way MUST NOT be lost. No clean-up may run while the server is in maintenance.

#### Scenario: Storage fails while a message is deleted

- **WHEN** a message with several files is deleted and storage refuses to remove one of them
- **THEN** the other files are removed
- **AND** the one that failed is removed once storage works again, without anybody asking

#### Scenario: A file is sent as it is cleaned up

- **WHEN** somebody sends an upload at the moment it is old enough to be cleaned up
- **THEN** either the file is sent and stays, or sending it is refused

### Requirement: Finding the files of a conversation

A member of a conversation SHALL be able to list the files shared in it and in its threads, newest first, a page at a time, and to narrow the list to photos, videos, audio, documents or other files. A page MUST neither repeat nor pass over a file, including among files shared at the same instant.

Somebody who is not a member MUST be refused the list as they are refused the files. The list MUST leave out whatever the conversation does not show that reader:

- files not sent yet, and files on messages that were deleted or have expired;
- files on messages whose expiry depends on being read, whether or not they have been read, since listing them would show the file without the message;
- in a channel, files from people the reader has blocked, and those in threads such people started, unless the reader moderates the channel. In a direct conversation, whose messages a block does not hide, those files SHALL be listed.

Each file SHALL name its message and, for a file sent in a reply, its thread. Listing files, and asking whether one is still there, MUST NOT count as having seen any message.

#### Scenario: Files shared at the same instant

- **WHEN** a member reads the list in pages and several files were shared at the same instant
- **THEN** each file appears once

#### Scenario: What the conversation hides, the list hides

- **WHEN** a channel the reader does not moderate holds files on deleted, expired and disappearing messages, and from somebody the reader has blocked
- **THEN** none of them is listed for that reader
- **AND** a file on a message that goes a set time after sending is listed until that time

#### Scenario: A blocked person's files in a direct conversation

- **WHEN** a member of a direct conversation has blocked the other person and lists its files
- **THEN** the files the other person sent there are listed

#### Scenario: Somebody outside the conversation

- **WHEN** somebody who is not a member of a public channel asks for its files
- **THEN** they are refused, as they are when they request one of the files

#### Scenario: A file from another server is listed before it is copied

- **WHEN** a file came from another server and nobody here has opened it
- **THEN** the list gives its name and size
- **AND** listing it does not fetch it

### Requirement: A person's own files

A person SHALL be able to list every file of theirs that counts towards their space, wherever they shared it, largest or newest first, together with the space they use and their limit. The files, counting identical ones once, and the uploads in progress MUST add up to the space used.

The list SHALL say where each file stands: sent, not sent yet, on a scheduled message, on a message that disappears once read, or the cover of an event. A file on a message that disappears once read MUST be given by its size, type, date and conversation, without its name, caption, preview, link or message. A conversation the person can no longer see MUST NOT be named, and the file in it SHALL still be theirs to delete.

#### Scenario: The list adds up

- **WHEN** a person has files that are sent, unsent, scheduled, disappearing, used as a cover and sent twice, and an upload in progress
- **THEN** their sizes, counting the file sent twice once, and the upload's declared size equal the space the server says they use

#### Scenario: A disappearing file does not say what it is

- **WHEN** a person lists their files and one is on a message that disappears once read
- **THEN** the answer holds its size, type, date and conversation, and not its name, caption or preview

#### Scenario: A file in a channel somebody has left

- **WHEN** a person who has left a private channel lists their files
- **THEN** the file they shared there is listed without the channel's name
- **AND** they can delete it

### Requirement: Content type verification

The server SHALL determine an uploaded file's type from its content rather than trusting a client-supplied name or declared type, and MUST serve attachments with headers that prevent the browser from interpreting them as active content.

#### Scenario: Declared type is not trusted

- **WHEN** a file's actual content does not match its declared type
- **THEN** the server treats it according to its detected type

#### Scenario: Attachments are served inertly

- **WHEN** any attachment is served
- **THEN** it is sent with headers that prevent content-type sniffing and prevent execution in the browsing context of the application

#### Scenario: Disallowed type is refused

- **WHEN** an operator restricts permitted types and a file outside that set is uploaded
- **THEN** the upload is refused

### Requirement: Previews and thumbnails

The server SHALL generate previews for supported file types, and clients MUST be able to display an attachment's nature without downloading it in full.

Preview generation MUST be resource-bounded and MUST NOT allow a malformed file to exhaust server resources or execute code.

#### Scenario: Image preview avoids full download

- **WHEN** a message with an image attachment is displayed
- **THEN** the client displays a reduced-size preview rather than downloading the full image

#### Scenario: Malformed file cannot exhaust resources

- **WHEN** a malformed or maliciously crafted file is uploaded
- **THEN** preview generation fails within its resource and time bounds
- **AND** the server continues serving other requests normally

#### Scenario: Unpreviewable file degrades gracefully

- **WHEN** a file type has no preview support
- **THEN** the client displays its name, size, and type without error

#### Scenario: Previews respect metered connections

- **WHEN** a client indicates a constrained connection
- **THEN** previews are requested at reduced size or deferred until requested by the user

#### Scenario: Nothing is fetched before it is asked for

- **WHEN** a reader's choice does not let media download by itself
- **THEN** no file, reduced-size preview or link preview is requested until the reader asks for that one

### Requirement: Link unfurling

When a message contains a link, the server MAY fetch it to produce a preview. Unfurling MUST be individually toggleable by the operator and by the user.

Unfurling MUST NOT be usable to reach hosts the server can access but an outside user cannot.

#### Scenario: Internal addresses are not fetched

- **WHEN** a message contains a link resolving to a loopback, link-local, or private network address
- **THEN** the server does not fetch it and produces no preview

#### Scenario: Redirects cannot escape restrictions

- **WHEN** an unfurl request is redirected to an address that would otherwise be refused
- **THEN** the redirect is not followed

#### Scenario: Unfurling is bounded

- **WHEN** the server fetches a link for preview
- **THEN** the request is subject to timeout, response size, and redirect-count limits
- **AND** exceeding any of them aborts the fetch without a preview

#### Scenario: Unfurling can be disabled

- **WHEN** an operator or a user disables link previews
- **THEN** no outbound fetch is made for that scope

#### Scenario: Private content is not leaked by unfurling

- **WHEN** a link is posted in a private channel
- **THEN** the fetch does not disclose the channel, its members, or the message content to the target host beyond the request itself

### Requirement: Original media is retrievable

Where the client reduces a file before uploading it, the person sending it SHALL be able to send the original instead, and MUST be told which they are sending.

A reduced copy is the default because most sharing is of photographs to be looked at, and on metered mobile data the original costs the sender money for detail nobody sees. Sending the original is a deliberate choice, not a hidden one.

An operator MAY set a size above which the original is refused, and that refusal MUST name the limit as any other refusal does.


#### Scenario: The reduced copy is the default

- **WHEN** a person attaches a photograph
- **THEN** a reduced copy is sent unless they choose otherwise

#### Scenario: Sending the original is offered

- **WHEN** a person chooses to send the original
- **THEN** the file is uploaded unreduced
- **AND** the interface says which was sent

#### Scenario: An oversized original names the limit

- **WHEN** an original exceeds what the operator permits
- **THEN** the refusal states the limit it exceeded

### Requirement: Direct transfers

Where a person wants to transfer a file the server will not store — because it exceeds the limits, or because they would rather it did not rest on a server at all — the client MAY offer a direct transfer between the two devices. Such a transfer MUST be offered as an alternative and never as the only route, MUST require the recipient to accept it, and MUST NOT be presented as more private than it is: the participants' addresses are visible to each other and to whatever relays the connection.

The negotiation SHALL travel over the server's existing authorised live connection, using the same connection servers as calls, and MUST be authorised on every message: only between the two people of an offer the recipient has accepted, both still members of the conversation. The file's bytes MUST NOT pass through or be stored by the server, except through a relay the operator runs and has allowed for this.

When the recipient is offline, declines, does not answer, or the connection cannot be made or fails part way, the sender MUST be offered an ordinary upload of the same file instead.

An operator MUST be able to turn direct transfers off, and to withhold the relay from them while keeping it for calls.

#### Scenario: A direct transfer is accepted before it begins

- **WHEN** a direct transfer is offered
- **THEN** nothing is sent until the recipient accepts

#### Scenario: Only the two people negotiate

- **WHEN** anybody other than the sender and the recipient of an accepted offer sends a negotiation message for it, or either sends one before it is accepted
- **THEN** it is refused and nothing is relayed

#### Scenario: A failed transfer falls back

- **WHEN** a direct transfer cannot connect or fails part way
- **THEN** the sender is offered an ordinary upload of the same file

#### Scenario: The recipient is warned honestly

- **WHEN** an offer is shown to its recipient
- **THEN** it says who is sending what and how large it is
- **AND** that accepting lets each device see the other's network address, and any relay see both

### Requirement: Deletion

Deleting a message SHALL make its attachments unretrievable, and storage occupied by attachments with no remaining references MUST be reclaimable.

#### Scenario: Deleted message's attachment is unreachable

- **WHEN** a message with an attachment is deleted
- **THEN** subsequent requests for that attachment are denied

#### Scenario: Orphaned storage is reclaimable

- **WHEN** a file was uploaded but never sent in a message, or an upload was begun and abandoned, for longer than the operator's chosen period
- **THEN** its storage is released without anybody having to run anything
- **AND** attachments still referenced are untouched

### Requirement: Deleting one file

A single file SHALL be deletable from a message without deleting the message. Its uploader may delete it, whether or not they are still in the conversation, and so may a member who may delete anybody's messages there. The message, its text and its other files MUST stay, and the message MUST say what type of file was removed. The deleted file MUST no longer be retrievable.

The answer SHALL say how much space was freed. Bytes that another file still uses MUST be kept, and free no space until the last of those files goes. A file on a scheduled message, or in use as an event's cover, MUST be refused with the reason until that message or event is changed.

Deleting somebody else's file MUST be recorded in the audit log with its uploader, size and conversation, and never its name. A file is deleted on this server only: other servers may keep their copies, and the client MUST say so where a conversation is shared with them.

#### Scenario: One of two files is deleted

- **WHEN** a person deletes the photo from a message that also carries a recording
- **THEN** the message keeps its text and the recording, and says that a photo was removed
- **AND** requests for the photo are answered as for a file that does not exist

#### Scenario: The same file sent twice

- **WHEN** a person deletes one of two copies of a file and then the other
- **THEN** the first deletion frees nothing and the second frees the file's size

#### Scenario: Who may delete a file

- **WHEN** somebody other than its uploader asks to delete a file
- **THEN** a member who may delete anybody's messages there succeeds, and the audit log records it without the file's name
- **AND** any other member is refused, and somebody outside the conversation is told there is no such file

#### Scenario: A file something else is using

- **WHEN** a person deletes a file that is on a scheduled message, or is an event's cover
- **THEN** it is refused, saying which of the two holds it

### Requirement: Malware scanning hook

The server SHALL provide an optional, operator-configured hook for scanning uploads before they are made available.

The hook MUST be disabled by default, MUST NOT require a paid service, and its failure MUST fail closed unless the operator has configured otherwise.

#### Scenario: Scanning is optional

- **WHEN** no scanner is configured
- **THEN** uploads proceed without one and the server does not require any external service

#### Scenario: Rejected upload is not delivered

- **WHEN** a configured scanner rejects an uploaded file
- **THEN** the attachment is not made available to recipients
- **AND** the uploader is informed

#### Scenario: Scanner failure fails closed by default

- **WHEN** a configured scanner is unreachable
- **THEN** the upload is refused unless the operator has explicitly configured fail-open
