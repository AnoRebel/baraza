# Privacy policy

<!-- TEMPLATE. Read the note below before publishing this. -->

## A note to the operator

This is a template, not a finished policy. Baraza is self-hosted: there is no
central service and no company behind it. Whoever runs a server decides what it
does, holds its database, and is the data controller for everyone on it. That is
you, and this document is yours to adapt.

Every place you must fill something in is written as `[LIKE THIS]`. Search for
`[` before publishing; anything left is a hole. Sections marked **Only if
enabled** describe optional features. If you have not turned one on, delete the
section rather than leaving it — a policy that describes things your server does
not do is as misleading as one that omits things it does.

**This is not legal advice.** What you are obliged to tell people, and what you
are obliged to let them do about it, varies by where you are and where they are.
For a server run in Tanzania for a Tanzanian community, the Personal Data
Protection Act 2022 and its regulations are the law to read, and registration
with the Personal Data Protection Commission may be required of you before you
process anything. If anyone using your server is in the European Union or the
United Kingdom, the GDPR may reach you regardless of where the machine is. Other
jurisdictions have their own rules.

Nothing here certifies compliance with any of that. It is a starting point,
written to be accurate about what the software actually does, so that a lawyer
you consult — or a member who asks — is reading something true.

The technical claims in this document were written against the source. If you
have modified your copy of Baraza, check that they are still true of yours.

---

**Server:** `[SERVER NAME]` at `[https://chat.example.org]`
**Operator:** `[OPERATOR NAME, AND LEGAL ENTITY IF THERE IS ONE]`
**Contact:** `[EMAIL ADDRESS FOR PRIVACY QUESTIONS]`
**In effect from:** `[DATE]`

## Who holds your data

`[OPERATOR NAME]` runs this server and is responsible for the personal data on
it. The data lives on `[WHERE — a machine in a named country, a named hosting
provider and region]`.

Baraza is open-source software. The people who wrote it do not run this server, do
not have access to it, and receive nothing from it. Questions about your data on
this server go to the operator above and nowhere else.

## What the software collects

This section describes what Baraza stores by design. It is written from the
database schema, so it is a complete account of the personal data the software
itself keeps.

### Your account

A username, and the lower-cased form of it used for lookups. Optionally a
display name, an email address, and whether that address has been verified.

If you have been suspended, the record keeps when, until when, who did it, and
the note they wrote.

Some settings you choose: interface appearance, interface language, whether you
send typing indication, whether links you post are fetched for previews, whether
push notifications may carry message text, who may open a direct conversation
with you, and which introductions you have already been shown.

How your own chats look, if you change it: the colours, the background, and the
picture behind your chats if you add one. The picture is drawn again when it
arrives, which removes what the file said besides, such as where it was taken.

### How you sign in

One record per way you can prove who you are. A password is stored only as an
argon2id hash. A passkey is stored as its public key and a signature counter.
A sign-in through another service is stored as that service's identifier for
you. **No recoverable secret is stored for any of them.** Each record carries a
label you chose, when it was created, and when it was last used.

If you ask to reset your password, this server stores a hash of the link it
mailed you, the address it went to, when it expires, and the IP address the
request came from — the last so that an attempt on your account is something an
administrator can see afterwards. The link itself exists only in that message.

If you turn on two-step sign-in, this server stores the shared secret your
authenticator app uses — it has to, because every code is derived from it — and
the hashes of your recovery codes, never the codes themselves. It also records
which thirty-second window your last accepted code came from, so the same code
cannot be used twice.

If you enrol a passkey, your account also gains a WebAuthn handle: a random
value your authenticator stores so it can offer this account when you sign in
without typing anything. It is deliberately unrelated to your account id or your
username, because the specification asks for a value that cannot be correlated
with anything else about you.

### Your sessions

Every device you are signed in on has a session, holding the browser or client
you used (the user agent string), your IP address, when it was created, when it
was last seen, and when it expires. The session token itself is stored only as a
SHA-256 hash, so a copy of the database does not hand anyone a working session.

You can see all of your sessions in the application and end any of them.

By default a session lasts `[720 hours / 30 days]` from when you signed in.
`[ADJUST IF YOU HAVE CHANGED server.session_lifetime.]`

### What you write

Messages are stored in an append-only log, each carrying its content, who sent
it, which conversation it belongs to, when, and a signature. Alongside them:
reactions, pinned messages, read positions, threads, scheduled messages you have
not sent yet, and drafts of the conversations you have arranged.

Your sender address is stored on each message next to your account identifier.
That is deliberate: it means a message stays readable after an account is gone.

Messages are indexed for search in a separate table holding the message text,
who sent it, which conversation, and when.

### Files you upload

The file itself, plus its detected content type, its size, the filename you
gave, any caption you wrote, who uploaded it, which conversation it was for, and
whether it has been marked sensitive and by whom.

Files are stored `[on the server's own disk / in an S3-compatible object store
at PROVIDER, REGION]`.

### Presence and activity

Whether you are currently connected, how many connections you hold, the status
you have chosen and any text with it, whether you are appearing offline, and
when you were last seen. Typing indicators, which expire on their own.

Which of these other people see is yours to set, under Settings → Privacy:
whether you are online, your status, and when you were last here can each be
withheld. A detail you withhold is left out of what the server sends to other
people rather than sent and hidden by the application. It is still recorded
here — the server needs your connection count to know whether to deliver a
notification — and a moderator reviewing a report can still see it, which is
written to the audit log each time.

### Notifications

What you have been notified about, why, and whether you have read it — kept on
the server so that reading something on your phone takes it off the list on your
laptop.

A reply you type in a notification is kept on your own device until this server
has it. See [what is kept on your device](#cookies).

### The audit log

Security and administration actions are recorded: who did what, to what, when,
from which IP address, and with which user agent. This includes signing in,
moderator actions, and changes to the server's settings.

The audit log references content by identifier rather than copying it, so it
does not become a second store of your messages. It is append-only — the
application has no path to edit or delete an entry.

By default audit entries are kept indefinitely, because a log that quietly
discards its own history cannot answer questions asked later. `[STATE YOUR
audit.retention_days SETTING IF YOU HAVE SET ONE.]`

### Moderation records

Reports about content — including a copy of what was reported, who reported it,
and who it was about — are kept after the reported message is deleted. That is
the point of them: removing something should not erase the report about it.

Channel bans, posting restrictions, and suspensions are each recorded with who
imposed them, why, and when they lift.

If you block another person, that is recorded. **The person you blocked is never
told**, by the interface or by the API.

### Invitations

If you were invited, the invitation record holds who created it, when, how many
times it may be used, when it expires, and — where an invitation was bound to
one person — the email address it was bound to. The invitation's secret is
stored only as a hash. A record of who accepted which invitation is kept.

### Your directory profile

`[DELETE THIS SECTION IF THE DIRECTORY IS SWITCHED OFF ON THIS SERVER.]`

Only if you create one. A directory profile holds what you choose to write — a
headline, a location, a description of your experience, an about section,
portfolio links, contact details (an email address, a phone number, a
website), the skills you list with what you say about each, and whether you are
available for work, what kind, and until when — along with who you have chosen
may see each part, and when it was created and last changed. None of it is
required. If you propose a skill for the server's list, the proposal records
that it was you.

Contact details are separate from the rest and visible to nobody but you unless
you choose otherwise. What you have hidden from somebody is left out of what the
server sends them, not sent and hidden by the application.

If you send or receive an enquiry through the directory, the record holds who
sent it to whom, its subject and text, when, and whether it was taken up,
declined or withdrawn. Its text is also the first message of the private
conversation it opens, which is kept like any other conversation.

If an enquiry becomes an engagement, the record holds the two people in it,
its title, its state, and every change of state with who made it, when, and any
reason they gave. It is visible to the two people in it and nobody else. If
either of you deletes your account, the record stays for the other, still
naming you by username.

If either of you writes a proposal in an engagement, the record holds each
version — the work, the timeline, each deliverable and its price, the currency,
who sent it and when — and each answer to it, with who answered, when, and what
they asked to change. If you both accept the same version, the agreement holds a
copy of its terms and when each of you accepted. These records cannot be
changed — the database refuses it, whoever asks — and nothing in the application
deletes them, because their purpose is to show what was agreed; deleting your
account removes the link to your account from them and leaves your username in
them, for the other person.
This server does not process payments: no card, bank or mobile-money details are
asked for or kept.

If you are listed by a company, the record holds which company, the role it
gave you, who invited you, and when you accepted. A company's own page holds its
name, description, location and who created it.

If a moderator verifies a claim on your profile, the record holds which claim,
a copy of what it said when they checked it, who verified it, when, and their
note on what they checked; and, if it is later revoked or cleared, when, by whom
and why. Other people see only that a claim was verified, by whom and when.

A moderator dealing with abuse can read your profile including what you have
hidden, and can change or clear it; each read and each change is written to the
audit log with the moderator's name and, for a change, the reason.

Deleting your profile removes all of it, and your company associations, at once,
and leaves your account as it was. Deleting your account removes your profile
with it. The directory is not shared with other servers.

## What the software does not collect

**There is no analytics and no telemetry.** Baraza contains no analytics library,
no crash reporter, no usage counter, and no code that reports anything to its
authors or to anyone else. No part of the software calls home. This was checked
against the source, not assumed.

The server does not track you across other websites, does not set advertising
cookies, and does not build a profile of you for any purpose other than
operating the service you are using.

## Cookies

One cookie: your session. It is HttpOnly, so scripts on the page cannot read it,
and `SameSite=Lax`, so it is not sent on cross-site requests. On a server served
over HTTPS it is also marked Secure.

It exists so you stay signed in. There are no analytics or advertising cookies,
because there is no analytics and no advertising.

**Kept on your own device.** So that you can read without a connection, the
application keeps the last 100 messages of the 20 conversations you opened most
recently, your list of conversations, up to 200 pictures and files you have
looked at, and how your chats look, with the picture behind them. These are
removed when you sign out, when your session ends, or when somebody else signs in
on the same browser.

**Messages that have not been sent** are kept on the device with their
conversation and the account that wrote them, also after you sign out. One that
waits goes when you sign in again. One marked as not sent, or that may not have
been, stays until you send it, delete it or move it back to the message box. The
application does not show them to anybody else who signs in there.

What you have started writing is kept until you send it, clear it or sign out. If
your session ends by itself, it stays on the device for you, and the application
does not show it to anybody else who signs in there.

**Replies typed in a notification** are kept on the device from the moment you
send them until this server has them. One that was not sent, or may not have been,
is kept with the conversation and thread it was for and the account that wrote
it. There is no time limit. It goes when it is put in your message box, where it
is kept like anything else you have started writing, when you delete it, or when
you sign out. If your session ends by itself, it stays for you until you sign in
again. The desktop application keeps these in a file in your own user folder; a
browser keeps them in its storage for this site.

**The barazas you added** to the desktop application are kept in a file beside
it: their addresses, which one you used last and whether you chose to stay signed
in there, and not who you are. An address goes when you remove that baraza, or, if your
keychain is locked then, once it has been opened and what it holds for that
baraza is gone.

**Staying signed in to the desktop application** is your choice. If you tick
"Keep me signed in on this machine", your username, your address and your session
are kept in your system's keychain, and never your password. The session is sent
only to the baraza it is from. It goes from the keychain when you sign out,
remove that baraza or take the tick away. When the session ends by itself, or you
end it from another device, it no longer works; the application takes it out the
next time it asks, and your username stays so that it can be filled in. Without
the tick nothing is kept after the application closes. An earlier version also
kept your password there. This one takes it out the first time it starts.

After you sign out, a browser also keeps the identifier of your account, so that
a reply typed in an old notification is neither sent nor kept. That goes when you
sign in there again.

**Removing a baraza from the desktop application** takes its address, your session
and replies from notifications that were not sent. What you had started writing
there, and messages that were not sent, stay on the device, and so do files you
saved. Sign out before you remove it, and what you had started writing goes too,
with the messages and pictures kept for reading without a connection.

**The camera** is used when you scan a code and in video calls, when you turn it on.
What it sees while you scan, and a picture you choose to find a code in, is read
on your device. It is not kept and not sent to this server or anybody else.

## What leaves this server

By default, almost nothing. Every item below is a feature the operator chose to
switch on, and each is off or avoidable unless they did.

**Only if enabled — link previews.** When someone posts a link, this server
fetches that page itself to read its title and description. The site being
linked to therefore sees a request from **this server's IP address**, not from
the person who posted or read the link. No message content and no account
information is sent — just an ordinary request for the page. The server does not
fetch the preview image; your client decides whether to load that, and if it
does, the image's host sees your browser.

You can turn off link fetching for links you post, in your own settings. The
operator can turn it off for everyone.

`[This server has link previews ON / OFF.]`

**Only if enabled — GIF search.** If the operator has configured a GIF library
(Tenor or Giphy), your search terms are sent to that provider. They are proxied
through this server, so the provider sees one server rather than your address
and a request per keystroke. Your search terms still reach the provider, and
their own privacy policy governs what they do with them.

`[This server uses GIF search from PROVIDER / does not use GIF search.]`

**Only if you choose it — translation.** You can have messages translated. On
this device, nothing leaves your computer. Through this server's own translation
instance, the text of the messages you translate goes to `[NAME / LOCATION OF
THE INSTANCE]`. If you connect a provider with your own key — LibreTranslate,
Google, Microsoft or DeepL — the text of the messages you translate, which may
be other people's, is sent to that provider through this server, and their own
privacy policy governs what they do with it. Your key is stored encrypted and is
never shown again; translations are kept so the same message is not translated
twice, and deleted when the message is edited or removed.

`[This server offers translation through: on-device / OUR INSTANCE / members' own
providers — or: does not offer translation.]`

**Only if enabled — push notifications.** If you allow notifications, your
browser gives this server an endpoint at a push service chosen by your browser
vendor (Google, Mozilla, Apple, Microsoft — whoever makes your browser). We
store that endpoint, the public encryption keys your browser generated, and the
user agent that subscribed, so you can recognise the device later.

Notification contents are encrypted to keys whose private halves never leave
your browser. This server cannot read a notification it sent, and neither can
the push service — but the push service does see that a notification was sent to
your device, and when.

A notification about a message carries the sender's name, the channel's name if
it is in a public one, and up to 140 characters of the text. So that you can
open the message and reply to it, it also carries the identifiers of the
conversation, the message, the thread if there is one, and your account; whether
a reply can be offered; and whether another server hosts the conversation. One
about a call says who is calling and where, with the identifiers of the
conversation, the call and your account. One about an event has its text and the
identifiers of the event and your account.

A reply you type in a notification goes from your device to this server. It does
not pass through the push service.

You can choose to keep message text out of notifications entirely, in your
settings. Then a notification says only that something arrived, and in which
channel if that channel is public. It still carries the identifiers of the
conversation, the message and your account, but not the thread, and it offers no
reply. A call still names the caller. The desktop application, which does not
use push, hides the text and the channel's name, and names the sender.

`[This server has push notifications ON / OFF.]`

**Only if you choose it — emailed summaries.** If you ask for a daily or weekly
summary of what you missed, we store how often, the hour, the day and your time
zone, and send the summary to the email address you have confirmed, through the
mail server this server's operator uses. A summary names the channels where
something went unread and counts it; it never contains what anybody wrote. It is
off until you turn it on, and turning it off stops it.

**Only if enabled — object storage.** If the operator stores attachments in an
S3-compatible object store rather than on the server's own disk, your uploaded
files are held by that provider.

`[Attachments are stored on this server's disk / at PROVIDER in REGION.]`

**Only if enabled — sign-in through another service.** If you sign in with an
external provider, this server sends that provider a request to authenticate
you, and receives back its identifier for you, and usually an email address and
whether the provider says it has verified it. That provider learns that you
signed in to this server, and when.

We store the provider's identifier for you and the email it asserted. We do not
store any access token the provider issued beyond the moment it is used.

`[This server offers sign-in through: PROVIDERS / only passwords.]`

**Only if enabled — malware scanning.** If the operator has configured a virus
scanner, uploaded files are passed to it. `[Say whether yours runs on the same
machine or elsewhere. If elsewhere, files leave this server.]`

**Only if enabled — media processing sidecar.** If configured, uploaded images
are sent to a separate process for preview generation. `[Say whether that
process runs on the same machine.]`

Nothing on this list is required for Baraza to work. A server with all of it
switched off makes no outbound request on your behalf at all.

## How long things are kept

**Messages** are kept `[indefinitely, unless a channel or the server sets a
retention period — STATE YOURS]`. When a retention period removes a message, its
content is blanked and the record of the message remains, so the conversation
around it stays intact and verifiable.

**Messages with a lifetime.** You can give an individual message a lifetime: a
duration after sending, expiry once everyone has read it, or a window that
starts when each person first sees it. For "once everyone has read it", what
counts is how far each person has read the conversation, so opening it counts for
everything in it. For a window that starts when each person first sees it, a
message counts once it has been on their screen for about half a second. Their
application tells the server which messages have been, and the server keeps when
each person first saw each message. When the message expires the content is
blanked the same way, and any files it carried are deleted. Another server that
shares the channel is not told, and may keep its copy.

**Attachments** live as long as the message carrying them, unless one is deleted
on its own. The file is then gone, but the message it was on still holds its name,
type, size and caption, and a fingerprint of its contents, until the message is
deleted too. The application does not show these. A file uploaded but never sent
is reclaimed.

**The picture behind your chats** is deleted when you replace it, remove it, or
go back to the normal look, and with your account if that is erased. A backup
made before then still has it, until that backup is deleted. The colours go when
you go back to the normal look.

**Sessions** expire at their stated time, or when you revoke them.

**Audit entries** are kept `[indefinitely / for N days]`.

**Reports and moderation records** are kept after the content they concern is
gone, because that is what makes them useful.

**Sign-in records in progress** — the short-lived rows that hold a sign-in
between leaving for a provider and coming back — expire within minutes and are
deleted the moment they are used.

**Typing indicators** expire on their own within seconds.

**Directory proposals and agreements** `[DELETE IF THE DIRECTORY IS SWITCHED
OFF]` are kept for as long as the engagement they belong to, and are not
changed after they are sent. They outlive the account of either person in them,
naming that person by username only, so the other keeps the record of what they
agreed.

## Your rights

Depending on where you live, you may have the right to see what data is held
about you, to correct it, to have it deleted, to object to how it is used, and
to complain to a regulator.

In Tanzania, the Personal Data Protection Act 2022 gives data subjects rights of
this kind, and the Personal Data Protection Commission is the body to complain
to. In the EU and UK, the GDPR does.

`[STATE HOW SOMEONE EXERCISES THESE RIGHTS WITH YOU: the address to write to,
how long you will take to reply, and what you will ask for to confirm who they
are.]`

**Be honest here about one limitation.** The software as shipped has no
self-service account deletion and no data export. There is no button a member
can press. Honouring a request to see or delete someone's data is something the
operator does by hand, against the database. If you cannot or will not do that,
say so plainly rather than promising a right you will not deliver.

A forgotten password can be reset by email only by somebody who confirmed an
email address, on a server that sends mail. Anybody else who loses their
password needs you.

**If you ask to be erased.** The software contains an erasure, but no button or
command runs it yet: the operator needs a developer to run it. This is exactly
what it does — worth reading before anybody promises more than it delivers.

Removed: your account and everything attached to it (credentials, sessions, push
subscriptions, notifications, memberships, reactions, blocks, preferences, the
picture behind your chats); the content of every message you sent; the search
index's copies of them; the copies any moderation report kept of your words; and
your name from the audit log.

Kept, and why:

- **The messages themselves, emptied.** Removing the rows would break the
  ordering of every conversation you took part in, which is other people's data
  as much as yours. What is left is a placeholder where a message was.
- **That an account existed**, shown as `erased@` this server. A conversation
  where one participant's messages have no author at all reads as broken rather
  than as erased.
- **Audit entries**, with your name replaced and the address and browser
  removed. A log with holes in it is not a log.
- **Reports other people made** about your messages, with the copied content
  removed. The complaint belongs to whoever made it.
- **What other people recorded about you.** Their messages that mention you, and
  a project's history of somebody adding you or assigning you an issue, still
  name you by address. Those are their records, and erasure empties only what
  you sent. Each project you were part of is given a fresh snapshot without you,
  so its current state no longer names you.

One consequence worth stating: an erased message can no longer be
cryptographically verified. The sender's address is part of what this server
signed, so removing it means the message cannot prove itself any more. That is
deliberate — your right to be erased outweighs this server's ability to prove
who said something you are no longer recorded as having said.

**What deletion can and cannot do.** Deleting an account removes the account and
the things attached to it. It does not remove messages the person sent: those
stay, with their sender address, because the message log is append-only and
removing entries from it would break the conversations other people are part of.
A member should understand this before they decide what to post. `[If you intend
to blank a departing member's message content by hand, say so. If not, do not
imply it.]`

## Who on this server can see what

**Other members** see what you post in the channels you share, your username and
display name, your presence and status, and your reactions.

**Only you** see how your chats look and the picture behind them. Nobody else on
the server is shown either, and neither is sent to other servers. Whoever runs
this server has the picture in its storage and backups, as with everything else
it holds.

**Moderators and administrators** see reports, the moderation queue, the audit
log, account details including email addresses, and session metadata.

**An administrator who manages storage** sees a list of every file on the server:
its size, type and date, who sent it, and the conversation it is in. A direct
conversation is listed by the names of the people in it. The names and contents of
files in conversations the administrator is not in are not shown.

**Administrators cannot read your direct messages.** This is enforced by the
server, not by policy: the ordinary endpoints will not return another person's
direct conversations to an administrator.

An administrator with access to the server's database or filesystem can read
anything stored there, including message content. No software prevents that. It
is worth saying plainly because it is true of every self-hosted service, and a
policy that implied otherwise would be false. `[NAME WHO HAS THAT ACCESS ON THIS
SERVER, AND ANY RULE YOU HOLD YOURSELF TO ABOUT USING IT.]`

## Security

Passwords are stored as argon2id hashes. Session tokens and invitation secrets
are stored only as hashes. Push notification content is encrypted to keys this
server does not hold.

`[STATE WHAT YOU DO: whether the server is served over HTTPS, whether the
database is encrypted at rest, how backups are stored and who can reach them,
and who has administrative access to the machine.]`

No system is perfectly secure. If there is a breach affecting personal data,
`[SAY WHAT YOU WILL DO AND HOW QUICKLY — Tanzanian and EU law both impose
notification duties with deadlines]`.

## Children

`[STATE YOUR MINIMUM AGE, IF ANY, AND HOW YOU HANDLE IT. Data protection law in
many places treats children's data differently, and consent given by a child may
not be valid.]`

## Changes to this policy

`[SAY HOW YOU WILL TELL PEOPLE WHEN THIS CHANGES — an announcement channel, an
email, a notice at sign-in — AND HOW MUCH NOTICE THEY GET.]`

## Contact

`[EMAIL ADDRESS]`

`[POSTAL ADDRESS, IF YOU ARE OBLIGED TO PUBLISH ONE]`
