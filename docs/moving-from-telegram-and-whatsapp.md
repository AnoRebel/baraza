# Moving from Telegram and WhatsApp

A community that already talks somewhere is being asked to talk somewhere else,
and that is a harder thing than it sounds. This describes what the move
involves: what an organiser decides before anybody is invited, how the shape of
a Telegram or WhatsApp community maps onto what Baraza actually has, and — at
length, because it is the part that decides whether the move sticks — what is
genuinely better and what is genuinely worse.

Nothing here is aspirational. Where Baraza does not have something, it says so.

On Baraza a community gets a _baraza_ of its own: a server it runs, holding its
members, channels, projects and calls. Barazas can connect to one another, but
nobody else's baraza is needed to run yours.

## Before anybody is invited

### Decide the registration policy

Who may create an account is a server setting, `registration.policy`, and it
takes one of four values. It changes while the server runs, so it is not a
decision that has to be right for ever — but it should be deliberate before the
first invitation goes out, because the wrong default is discovered by strangers.

![The Who may join section of the server settings, with the policy set to Only with an invitation and a box for the email domains the domain policy allows](images/moving-from-telegram-and-whatsapp/registration.webp)

| Policy       | Who may register                                     |
| ------------ | ---------------------------------------------------- |
| `open`       | Anybody who finds the server                         |
| `invitation` | Only somebody holding an invitation                  |
| `closed`     | Nobody; an administrator creates every account       |
| `domain`     | Anybody with an email address in a domain you listed |

The shipped default is `open`. For a community moving off Telegram, `open` is
usually wrong on day one and sometimes right later: a Telegram group with a join
link has a membership somebody curated, and reproducing that on a server anybody
can register on discards the curation. `invitation` reproduces it.

`domain` suits a company or a university chapter, and suits a general community
badly — members do not share an email domain.

`closed` is the strictest and costs the most: every account is an administrator's
job, including every correction of a typo'd username.

Most communities want `invitation` for the move and can loosen it afterwards
once they have seen what turns up.

### Understand how little a new account can do

Baraza has no fixed account types. Authority is a set of named permissions
collected into roles, and roles are assigned to people. The permissions that
matter when planning a move:

- `channel.create` — creating channels.
- `message.pin` — pinning speaks for the channel rather than for the person, so
  it takes a permission where reading what is pinned does not.
- `channel.invite` and `user.invite` — admitting somebody to a channel you are
  in, and to the server.
- `moderation.review` and `moderation.restrict` — handling reports, and
  restricting somebody from posting.
- `server.configure` and `server.administer` — changing policy and granting
  permissions. These are the accounts worth attacking.

**Two roles exist without you doing anything.** `Administrator`, carrying
`server.administer`, goes to the first account during first-run setup.
`Member` goes to every account as it registers. It lets people read and post in
the channels they belong to, create channels, invite others to a channel, start
projects, schedule events, and call where calls are switched on.

That default is a choice, not a fact. If your community would rather channels
were an organiser's business, take `channel.create` away from `Member` — one
call, and nothing else about the server changes:

```
PUT /api/admin/roles/{member-role-id}/permissions
{ "permission": "channel.create", "granted": false }
```

Roles beyond those two are yours to make. A `Moderator` who can suspend accounts
but not reconfigure the server is a role, two granted permissions and an
assignment — which is worth setting up before the move, so that the people who
moderated your Telegram group are moderating here on the first day rather than
asking you to do it for them.

Some permissions can be given for one channel alone: renaming it, archiving it,
and taking somebody out of it. That is the nearest thing here to a Telegram
group's own admins.

Decide who holds what before the move rather than during it. An organiser who
was an admin in Telegram is not automatically anything here.

### Decide whether a second factor is required

`auth.second_factor.policy` is `optional` by default; `administrators` requires
one of anybody who can configure the server, and `everybody` of everyone.

`administrators` is the setting most servers want. Requiring one of a whole
community that has not been warned is a community locked out on a Tuesday
morning, and a password reset only rescues people who confirmed an email
address — see below.

### Understand what password recovery needs

This is the single most important thing to know before inviting anybody.

Baraza resets a forgotten password by email, and only for somebody who has
confirmed an email address — on a server that can send mail. Somebody who
never gave an address, or never confirmed it, or whose server sends no mail,
has no way back in on their own: an administrator has to intervene. Somebody
who loses both their authenticator app and their recovery codes needs the same.

Configure mail (see the hosting guide) before inviting anybody, and tell people
in the invitation itself to confirm their email address from their settings.
"Confirm your address, and keep your password somewhere" is advice that costs
nothing to give and a great deal to omit.

## How accounts get created

### Invitations

An invitation is a link, a square code that a phone reads with its camera, and a
short code to type. The link and the square one are the same thing: send the
link, show or print the code. The short one is for reading out to one person, on
a phone call for example.

**Invite** on the People page makes an invitation that works for seven days. One
made [through the API](integrating.md#invitations) can last for another time, be
used a set number of times, or be for one email address, so that forwarding it
achieves nothing. **Cancel invitation** stops one at once, which is all that can
be done about a link somebody already has.

**If you move at a meetup, show the code on a screen or send the link.** Do not
ask the room to type the short code. Everybody there shares one internet
connection, and mistyped codes from one connection
[are limited](hosting.md#limits-on-signing-in-and-joining).

![Invitations on the People page: one bound to an email address and used 0 of 1 times, one for anybody with the link used 0 of 40 times, each with Cancel invitation, and an Invite button](images/moving-from-telegram-and-whatsapp/invitations.webp)

An invitation admits somebody to the server, or to a single channel and nothing
else. They are separate things.

Two behaviours worth knowing before you field the support questions:

- **A refusal never says why.** Expired, used up, cancelled, meant for somebody
  else and never having existed all produce the same message, because a response
  that distinguished them would tell somebody guessing codes when they had
  guessed right. When a member says "it doesn't work", the answer is to issue a
  new one rather than to diagnose.
- **A pasted invitation link previews as an invitation to the server and never
  names the channel**, and it previews identically whether it is valid or
  invented. Posting one into your old Telegram group shows everybody in that
  group an invitation, which is usually what you want, and tells nobody which
  channel it is for.

### Bulk invitations are one at a time

There is no bulk import of members, no "invite everybody in this list", and no
way to pre-create accounts from a spreadsheet. For a community of a few hundred
people, the realistic approach is one multi-use invitation posted where the
community already is, with an expiry, rather than individual invitations issued
to each person.

That is a trade: a multi-use link is a link anybody who sees it can use. Give it an
end rather than leaving one open for ever.

### What a member does

They open the server's address in a browser, register with a username and a
password, entering the invitation if your policy requires one, and they are in.
There is no app to find in a store and no account with anybody else to make.

If your operator has configured them, signing in through another service —
GitHub, a self-hosted Forgejo, Keycloak — and passkeys are both available. Both
are the operator's setup rather than the member's, and neither is on by default.

## Mapping what you have onto what Baraza has

### The short version

| On Telegram or WhatsApp    | On Baraza                                       |
| -------------------------- | ----------------------------------------------- |
| Group                      | Channel — public or private                     |
| Forum topic                | A channel, or a thread on a message             |
| Broadcast channel          | A channel where only organisers may post        |
| Pinned message             | Pinned message, listed together for the channel |
| Group admin                | A role carrying the relevant permissions        |
| Direct message             | Direct message                                  |
| Group of 3+ people in a DM | A direct conversation with several people       |
| Voice or video call        | Calls, where your server switches them on       |
| Disappearing messages      | Disposable chats, and per-message lifetimes     |
| Bots                       | Applications and webhooks, which you connect    |

### Channels

A channel is a named conversation, public or private. Public means anybody on
the server can find it and join; private means only its members can see it — and
genuinely see it, not merely open it. Somebody who is not a member cannot tell a
private channel they are not allowed into from one that does not exist, anywhere
in the application or the API.

That is a real improvement over a Telegram private group, which announces its
existence to anybody who gets a link.

Channels can be archived, which keeps every message readable and refuses new
ones, and restored again. This is the right thing to do with a channel whose
purpose has passed — better than deleting it, because the history survives.

### Topics and threads

A Telegram forum with topics maps onto Baraza in one of two ways, and the choice
matters.

**Make each topic a channel** when the topics are durable — `#jobs`, `#android`,
`#events`. Channels are what people join, mute, and search within.

**Use threads** when the tangent is a tangent. Any message can become a thread,
and replies live in a panel beside the conversation rather than in the main
timeline, so a long argument does not bury everything else. The conversation
shows how many replies each thread has.

![A thread open in a panel beside the channel, the original question at the top and four replies under it](images/using-baraza/thread.webp)

A thread inherits its channel's permissions and visibility, so there is no way
to make a thread more open than the channel around it.

The mistake to avoid is making a channel per topic when the topics are really
threads. Thirty channels with four messages each is worse than three channels
with threads in them, and this is the most common thing a community gets wrong
in the first month.

### Announcement channels are a permission, not a channel type

Baraza has three kinds of conversation — a channel, a direct conversation, and a
disposable chat. There is no read-only or broadcast channel type, and none is needed:
posting in a channel takes `channel.post`, and a permission can be withdrawn for
one channel.

Everybody holds the Member role, so withdrawing `channel.post` from Member in the
announcement channel stops everybody posting there, and granting it in that
channel on a role of your own — an `Announcer` — lets the few back in. Member is
a baseline the other roles override; it is the one place a grant beats a denial.
Administrators post there regardless. The two calls are in
[hosting](hosting.md#roles).

Two things to know before relying on it:

- The grant has to name the channel. A role granting `channel.post` everywhere
  does not reopen a channel where Member has been refused it.
- Everybody still reads it, because reading is a separate permission
  (`channel.read`). Withdraw that too and the channel is closed to Member
  altogether — the way to make a channel only the organisers can see.

Restricting a person from posting is still there for what it was always for —
one person, one channel, for a while — and it applies on top of all this.

### Pinned messages

Pinning works, and pinned messages belong to the channel rather than to the
person who pinned them — they are listed together, and pinning takes a permission
where reading what is pinned does not.

This is the natural home for what a WhatsApp group keeps in its description and
a Telegram group keeps pinned: the rules, the code of conduct, the link to the
next meetup.

Pinning a _conversation_ to the top of your own list is a different thing: only
you see it. It is in [the conversation's menu](using-baraza.md#keeping-a-conversation-to-hand).

### Admins

There is no "admin" checkbox. Authority is a role carrying named permissions,
and a moderator who can remove messages and restrict posting is a different role
from an administrator who can change registration policy — keeping them separate
is the point of the system.

Roles are made and handed out in **Settings → More → Administration → Roles and
permissions**. [Setting up a moderator](hosting.md#setting-up-a-moderator-from-the-screen)
takes a few minutes. Do it before the move, so that your moderators do not have
to be administrators.

Everything a moderator does — removing a message, removing a channel, suspending
an account, restricting somebody, banning them from one channel — is recorded in
the audit log with its reason and its duration, and all of it is reversible.
Neither Telegram nor WhatsApp gives you that record.

### Direct messages

One-to-one direct messages work, and administrators cannot read them. Not
"should not" — an administrator using the ordinary endpoints cannot retrieve
other people's direct conversations, and that is enforced by the server.

Each person controls who may open a conversation with them: anyone, only people
who share a channel, or nobody.

**A direct conversation can have several people in it.** A WhatsApp group of five
friends can be one. You cannot name it or add somebody to it later: adding people
starts a new conversation. For a group that will change, make a private channel
instead.

## What to expect

This is the section to read to the sceptics in the community, and the one to be
honest in. A guide that oversells is one nobody trusts the second time.

### What is lost, and is not coming back in the move

**No message history comes with you.** There is no import from Telegram, no
import from WhatsApp, no bridge, and no bot that copies the old conversation in.
Nothing migrates. Years of scrollback — the answer somebody gave about tax
registration in 2023, the link to the venue, the argument that settled a
convention — stays where it is. The new server starts empty on its first day.

This is the largest single cost of the move and the one most likely to be
underestimated. Plan for it: see the cut-over section below.

**Calls have to be switched on.** Voice and video calls work, for a few people or
for larger meetings, but whoever runs the server has to
[set them up](hosting.md#calls) first. They work in a browser and in the desktop
application on Windows and macOS. On Linux, use a browser.

**A forgotten password can be somebody's problem.** Covered above; it belongs in
this list too. Whoever has not confirmed an email address needs an administrator
to get back in.

**No account deletion and no data export — for anybody.** There is no button a
member can press to leave and take their data or to erase it, and there is no
administrator button either. The strongest action the application offers against
an account is suspension, which invalidates its sessions and leaves everything
else in place. Actually deleting an account is a database operation, and
producing a copy of somebody's data is another one. If your community has members
who will ask — and under Tanzania's Personal Data Protection Act 2022 they have
the right to — decide who will do that work, by hand, before you promise it.

**Deleting an account does not delete its messages.** Even done directly in the
database, the messages stay: the sender identifier is cleared but the sender
address is kept alongside it, because the message log is append-only and removing
entries would break the conversations other people were part of. A member should
understand that before they decide what to post. It is not what people expect
from "delete my account" in a consumer app, and saying so late is worse than
saying so now.

**Formatting is Markdown, not Telegram's.** Bold, italic, strikethrough,
inline code, quotes, lists, links and fenced code blocks all work — written the
way GitHub writes them. Most of what a Telegram or WhatsApp user types carries
over: `**bold**`, `~~struck~~` and code in backticks mean the same here. Two
differ: `__text__` is bold here, not italic (use `_text_` for italic), and
WhatsApp's `*bold*` is italic here. Code blocks
keep their indentation, scroll sideways instead of wrapping, name their
language, highlight it, and have a copy button; that is the main reason a
developer community wants them. There is no spoiler or underline formatting,
and no rich-text toolbar that hides the marks — the marks are what you type,
with `Ctrl B`, `Ctrl I` and friends to type them for you. Members who prefer
plain text can switch formatting off for themselves.

**Federation is opt-in, and young.** Servers can connect and share
conversations, so people on different servers can talk — but only once both
operators have switched federation on and connected the two. A community
running alone has conversations with people on its own server and nowhere
else.

**No native mobile app in any store.** The mobile experience is the web
application installed to the home screen: its own icon, no browser furniture, and
notifications with the browser closed where the operator has configured them. It
is a good progressive web app, and it is not an app anybody will find by
searching Play Store for it. Every member has to be given a link and told to
install from the browser menu, which is an extra step that some people will not
complete without help.

**No gallery of ready-made bots.** Bots work: an
[application](webhooks-and-apps.md#applications) can post in the channels it is
put in, with buttons and forms people can answer, and a
[webhook](webhooks-and-apps.md#incoming-webhooks) lets another service post
there. But there is no BotFather and no collection to choose from. Whatever your
community relies on a Telegram bot for today, somebody will have to write or
connect.

**Somebody is now responsible for the server.** This is the one that is easy to
agree to and hard to live with. If the machine runs out of disk, or Postgres
stops, or the TLS certificate expires, or the host has an outage, the community
cannot reach each other at all — and the usual channel for telling everybody
what has happened is the thing that is down. Telegram's operators do this work
invisibly and for free. Someone in your community now does it, and needs a
second person who can do it when they are unreachable.

Backups are part of that responsibility. The server can take them on a schedule,
but only once somebody [sets that up](hosting.md#backup), and they should be
copied to another machine. A backup nobody has
restored is a belief rather than a backup — restore one into a throwaway stack
and read a message from it before you need it for real.

### What is genuinely better

**A private channel is actually invisible.** A refusal that distinguished "not
allowed" from "does not exist" would confirm the channel is there, and Baraza
refuses identically in both cases, everywhere.

**Administrators cannot read direct messages**, enforced by the server rather
than by policy. The caveat is real and stated plainly: anybody with access to the
machine's database or filesystem can read anything stored there. That is true of
every self-hosted service, and of Telegram's own servers, and no software
prevents it. What it means practically is that the list of people who can read
your community's direct messages is now a list your community chooses, and knows.

**Search that respects permissions.** One box searches messages, channels and
people together. It never returns anything you could not otherwise read — no
messages from channels you are not in, and no channel you could not discover.
There is no query syntax to learn, and searching across the whole community
rather than one group at a time is something neither Telegram nor WhatsApp offers
in any useful form.

**A real moderation record.** Reports, a moderation queue, and an audit log where
every action carries its reason and its duration. Reporting is
anonymous to the reported person. Blocking is invisible to the blocked person,
and moderators keep their full view regardless, because a moderation problem
somebody can hide from moderators is not one anybody can deal with.

**Deletions leave evidence.** A deleted message leaves a placeholder: the content
goes, the fact that something was there and was removed stays. An edited message
says it was edited. Quoting somebody who can then make the original silently
disappear is the specific problem this avoids.

**Unread state that converges.** Kept on your account rather than in each
browser, so reading something on your phone clears it on your laptop.

**Notifications designed to be bearable.** Nothing is raised for the conversation
you are looking at. A notification is withdrawn when you read the thing
elsewhere. A burst of messages arrives batched rather than one buzz each. Push
notifications can be set to hide their content, so a push about a private
conversation says that something arrived without saying what.

**It works on the phones your members actually have.** Offline messages queue and
send when a connection returns, and the queue survives the tab being closed.
Images are reduced before sending by default, with the original an explicit
choice — which matters on metered data.

**It costs nothing to run** beyond the machine. No account with anybody, no API
key, no paid service. Everything optional is genuinely optional and off by
default.

**You can leave.** The data is in a Postgres database you control and the
software is open source. Whatever else is true of this move, it is the last one
you are forced to make.

### What is different without being better or worse

- **"Last seen" is each person's choice.** People choose whether others see that
  they are online, their status, and when they were last here. Separately, a
  person can set Available, Busy, Away or Appear offline.
- **Typing indicators can be switched off**, by each person for themselves.
- **Reactions are emoji, and GIFs upload like any other file.** A GIF tab in the
  picker exists where the operator has configured a provider.
- **Muting is on or off, not for eight hours.** Each conversation can be muted, or
  set to tell you only when somebody names you.
- **A scheduled message can be changed or cancelled** until it is sent.

## Doing the move

### Run both for a while

Do not cut over on a Monday and hope. Run the new server alongside Telegram and
WhatsApp for a few weeks — long enough that the sceptics have used it, and long
enough that whoever is operating it has restored a backup once.

### Who moves first

Start with the organisers and the people who post most, not with everybody. A
server with four hundred accounts and no conversation in it reads as abandoned,
and people who join an empty channel do not come back. Get twenty people talking
first, then invite the rest into somewhere that is already alive.

### Set up the channels before anybody arrives

Make the handful of channels you actually want and pin what belongs in them —
the rules, the code of conduct, the introduction. Members can create channels too,
unless you take that away, so it helps if the shape is there before they arrive.

Resist making one channel per topic on day one; most of those should be threads,
and a server with thirty empty channels is harder to join than one with four busy
ones.

![A member's sidebar on a small community: a handful of channels with unread counts, a private organisers channel, and channels they have not joined under Browse](images/moving-from-telegram-and-whatsapp/channels.webp)

### Pick a cut-over date and name it

A date when the organisers stop answering questions in the old groups and answer
them in the new one. Announce it more than once, and in the old groups, where
everybody still is.

The cut-over that works is about where _organisers_ reply, not where members are
forbidden to post. You cannot make people move; you can make the new place the
one where things happen.

### Do not delete the old groups

Two reasons, and the first is the one that matters.

**The history is only there.** Nothing was imported and nothing can be. Deleting
the Telegram group deletes the community's archive permanently. Keep it, even
long after nobody posts in it.

The second reason is that a group with a pinned pointer to the new server is how
people who were inactive for six months find you. Set the old group to
announcements-only if the platform allows it, pin a message saying where
everybody went and how to get an invitation, and leave it be.

### Expect a long tail

Some members will not move. Some will install the PWA, use it twice and drift
back. That is normal, and it is not a verdict on the software — it is what
happens whenever a community changes where it talks. Plan for the old groups to
have a slow-declining population for a year, and for somebody to keep answering
there.

## Data and privacy, honestly

When the community runs its own server, the data stops being Telegram's problem
and becomes the community's responsibility. That cuts both ways and both should
be said.

**What improves.** The messages are in a database your community controls rather
than one nobody in Tanzania has access to or standing over. There is no
advertising business attached, no analytics beyond what the software stores to
work, and no third party receiving anything by default — a server with the
optional features off makes no outbound requests for link previews, GIF search or
anything else.

**What the operator can see.** An administrator cannot read direct messages
through the application. An administrator with access to the machine's database
or filesystem can read anything stored on it, including message content. No
software prevents that, and it is true of every self-hosted service. The
difference from Telegram is not that nobody can read it — it is that the people
who can are people your community chose and can name.

Name them. `docs/privacy-policy.md` is a template to adapt, and it has a place to
state who holds that access and what rule they hold themselves to. Publish the
result before you invite anybody, not after somebody asks.

**What members should be told up front**, because these are the things that
surprise people later: there is no data export, deleting an account does not
delete its messages, and a forgotten password can only be reset by somebody who
confirmed an email address.

## What members need

**A browser**, and the server's address. That is the whole requirement.

**The web app installed to the home screen**, on a phone — its own icon, no
browser furniture, notifications with the browser closed where the operator has
configured them. It is worth walking people through this once, in person or with
screenshots, because "add to home screen" is buried in a browser menu and the
people who most need the reminder are the ones least likely to find it.

**The desktop client, optionally.** It is the same interface in a native window,
and it adds operating-system notifications, a tray icon carrying the unread count, and
launching at login. It is installed once and pointed at your server, because the
application cannot know which server is yours. Building it is documented in
`apps/desktop/README.md`; on a phone or tablet the installed web app is the one
to use.

## Realistic scale

**One server, one process, one database.** Multi-node deployment is not
implemented. That is the shape of the deployment and it will comfortably hold a
community.

**One to two gigabytes of memory** for the machine. The server process targets
under a gigabyte; Postgres wants its own share, and attachments want disk rather
than memory. A cheap VPS is the intended deployment, and that is a design
constraint rather than a hope.

**No limits are set by default.** `limits.max_users`, `limits.max_channels` and
`limits.max_storage_bytes` all default to zero, which means no limit — a limit
nobody chose is a limit that surprises somebody. They are there when you want
them, and the one most worth setting early is storage: attachments are the thing
that fills a disk, and a full disk stops the server.

**Attachments are the thing to watch**, not messages. Text is small and
predictable. A community that shares screenshots and PDFs will grow its
attachment store faster than anybody expects, which is why the compose file keeps
the database and the attachments in separate volumes — so that they can be backed
up on different schedules and sized independently.

## Where to read next

- **[Using Baraza](using-baraza.md)** — what the application does, for the people who
  will use it. The document to send to members.
- **[Hosting](hosting.md)** — deploying, TLS, backup and restore. The document
  for whoever is responsible for the machine.
- **[Privacy policy](privacy-policy.md)** — the template to adapt and publish
  before you invite anybody.
- **[Terms of use](terms-of-use.md)** — the other template, covering acceptable
  use, moderation and content ownership.
