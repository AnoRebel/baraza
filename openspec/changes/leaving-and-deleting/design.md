# Taking a break and deleting an account

## What it is for

People should be able to leave without asking anybody, and come back if they change their mind. Most of them are not technical, so each choice says what will happen in plain words before it happens.

Success is somebody leaving in under a minute, knowing what stays and what goes.

**Not in this change:** downloading a copy of your data; removing copies held by other barazas; removing people from backups already made; the wording pass over the rest of the interface.

**It has failed if** something is described as deleted and is not, if a wrong click cannot be undone during the wait, or if a baraza is left with no admin.

## Approaches

1. **Pause first, delete later (chosen).** Both choices put the account in the same quiet state. A deletion also has a date, and a background job finishes it. One state to get right, and cancelling is just signing in.
2. **Delete at once, keep a hidden copy for the wait.** Others see the person gone immediately, but bringing somebody back means rebuilding memberships, reactions and roles from a copy, which can go wrong.
3. **Ask an admin.** Almost no work, but it depends on an admin answering, and app stores require deletion inside the app.

## What people see

**Settings → Account → Leaving**

```
Take a break
  You'll be signed out everywhere and won't get notifications.
  Sign in any time to pick up where you left off.
                                              [ Take a break ]

Delete my account  ⓘ
  Your account is deleted after 30 days.
  Changed your mind? Just sign in before then.
                                        [ Delete my account… ]
```

"Delete my account" asks one question, with neither answer chosen in advance:

```
What should happen to the things you shared?

( ) Keep my messages and files
    Others can still read them. They'll show "Deleted account"
    instead of your name.

( ) Delete them too
    Your messages are emptied and your files are deleted,
    including in direct chats.

  ▸ What can't be deleted

Enter your password to confirm it's you   [            ]

        [ Cancel ]   [ Delete my account on 23 January ]
```

**What can't be deleted**, closed at first, says:

- Work you did with others stays, without your name on it: issues, calendar events and company pages.
- Other people's messages stay, including ones that mention you or forward something you wrote.
- Other barazas may keep copies of messages sent to them.
- Reports and the admin activity log stay, without your name.
- Backups made earlier keep your data until they are removed.

If they are the only person in a project or company, the screen names it and says it will be deleted too.

When somebody signs in again they see one line: "Welcome back. Your account is active again." After a cancelled deletion it adds "It won't be deleted."

If mail is set up and their address is confirmed, they get an email when a deletion is booked and another 3 days before it happens. Both say how to cancel. The one about booking matters most: it is how somebody learns that another person did this.

## The rules

### While away

The same for a break and for a booked deletion.

- Every session ends, on every device. API tokens and private calendar links stop working, and start again on return.
- They are left out of people search, the directory, member lists and the list of people to mention.
- No push, no email digests, no ringing, no automatic replies. Notifications still collect for their return.
- Messages they scheduled are not sent. On return, those whose time has passed are listed as not sent, to send or remove.
- Their past messages stay, with their name. Somebody opening a direct chat with them sees "This person isn't active right now", which does not say whether they are on a break or leaving.
- Webhooks and apps they added to a channel keep working: those belong to the channel. Their own outgoing webhooks pause.

### Coming back

Any completed sign-in ends the break or cancels the deletion, whichever way they sign in and including any second step. This belongs in `identity.StartSession`, the one place every sign-in reaches.

A suspension is separate and is never lifted this way. Today only the password path refuses a suspended person: a passkey or a provider still gets as far as `StartSession`, and the session is refused when it is first used. `StartSession` must therefore refuse a suspended account before it ends a break or cancels anything. A deletion booked before a suspension still happens.

### Deleting

| | Keep what I shared | Delete it too |
| --- | --- | --- |
| Account, sign-in, sessions, settings, reactions, memberships, profile, picture | gone | gone |
| Message text | stays | emptied |
| Files they sent | stay | deleted |
| Name and address on messages and files | "Deleted account" | "Deleted account" |
| Copies in search | stay, without their name | gone |
| Copies of their words in reports | stay | emptied |
| Admin activity log | stays, without their name | stays, without their name |
| Agreements made with another person | stay, as the privacy policy says today | same |
| Issues, calendar events and company pages shared with others | stay, without their name | same |
| Projects and companies with nobody else in them | gone | gone |
| Other people's messages that mention or forward them | stay as written | same |

- **Files go through the `storage_deletions` queue**, filled in the same transaction that removes their records. `attachments.Service.Delete` cannot be used here: it drops the record first and ignores a storage failure, leaving nothing to retry. The queue must count what still uses the bytes immediately before removing them, because two uploads of the same file share them. Files uploaded but never sent go in both cases.
- **Their name is stored in more places than their account.** The next section lists them.
- **Channels are left before the account goes**, as if they had left themselves, so other barazas stop listing them. Deleting messages is not announced to other barazas: deleting a single message is not announced today either.
- **Messages kept lose their proof of origin.** The address is part of what was signed. This is what erasing already does, for the reason given in `erasure.sql`.
- **Their usernames are held**, the last one and any still held from earlier changes, for the operator's existing holding period, 90 days by default, so nobody can take one straight away and be mistaken for the person. Only the names and the dates they are free are kept. It is separate from messages: once the address on them is `erased@`, a new owner of the name is never shown as their author.
- **The email address is free at once** for a new account.
- `erased` becomes a reserved username.

### Where a name or address is left behind

The erasing code misses all of these today. Each is cleared for both choices unless it says otherwise.

- **Their own join and leave events**, whose content names them.
- **Files and search:** `attachments.uploader_address`, `message_search.sender_address`.
- **Things they did to others:** `pinned_messages.pinned_by_address`, `channel_bans.banned_by_address`, `posting_restrictions.restricted_by_address`, `profile_verifications.verified_by_label`, `notifications.actor_address`.
- **Invitations:** `created_by_address`, and `bound_to` where it holds their email.
- **Reports:** `subject_address` and `reporter_address`.
- **The activity log:** entries about them that have no `actor_id`, such as recovery requests and failed sign-ins, which hold an email or username and an IP address; and their names inside `detail`, in their own entries and other people's.
- **Webhook deliveries**, which store whole messages with the sender: deleted, for "Delete them too"; for "Keep", deleted once delivered or given up on.
- **Admin records:** `server_config.updated_by`, `backups.created_by`, `operations.requested_by`.

Agreements, proposals and engagements keep the username. The database refuses edits to agreements and proposals, and the privacy policy already says so. Other people's events, and a project's history, also keep it: changing them would alter other people's signed records.

The builder should search every table for a stored name, address, email or IP rather than rely on this list.

### The wait

`accounts.deletion_wait_days`, 30 by default, whole days from 7 to 90, on the admin settings page. The date is fixed when the deletion is booked: changing the setting later moves nobody's date.

### Safeguards

- **Proving who they are** uses the existing `confirmIdentity`: the password, or, for an account without one, a sign-in within the last 15 minutes. It does not refuse API tokens or limit attempts by itself, so these routes do both, as changing a username does. Its message about changing a username needs wording for this use.
- **The only admin cannot leave**, for a break either. The same goes for the only admin of a project or company that has other people in it. The screen names each one and links to where to hand it over.
- **People who are away or suspended do not count as admins** in that check, nor in the existing checks on changing roles. Otherwise two admins could each leave because the other was there. Today the count includes suspended admins, so this fixes that too.
- **Guests in a call and accounts belonging to apps** cannot use any of this.

### Admins

- The person's page under Admin shows "On a break" or "Will be deleted on 23 January".
- An admin can book a deletion for somebody who asked and cannot sign in. It needs `server.administer`, a reason, and one of the two choices. The wait and the emails are the same, and the person can still cancel by signing in. An admin cannot do this to another admin.
- An admin can cancel a deletion an admin booked, but not one the person booked.
- Booking, cancelling and finishing are each recorded in the activity log. The finishing entry has the counts of what was removed and no name.

## How it is built

- **`users` gains** `away_since`, `delete_after`, `delete_content` and `deletion_booked_by`. A deletion always sets `away_since` too. Suspension columns are untouched.
- **A held-names table** with the folded username and the date it is free. Registration and renaming check it with the existing check.
- **`rooms.Service.Erase` becomes one function with a choice**, run in one transaction. It is only reached by a test today, so changing it breaks nothing.
- **The job** runs with the existing background sweeps. For each account past its date it locks the row and checks again that the deletion is still booked, so signing in at the last moment wins or loses cleanly and never half-happens. Stored files are removed after the transaction commits, from the queue, so a failure is retried on the next run.
- **Several servers sharing one database** are safe because of that lock.
- **If the person has become the only admin since booking**, the job leaves the account alone, logs it, and tries again the next day.

## Left to the builder

Names of routes, functions and components; where the job is scheduled; the exact email layout.

## Checks that matter most

- After "Delete them too", none of the person's messages, address, username, email or files can be found in any table or in storage, except where the rules above say they stay.
- After "Keep", every message still reads the same, and nothing names the person except where the rules above say so.
- A new account with the old username is not shown as the author of anything old.
- When two people uploaded the same file, deleting one person leaves the other's working.
- A storage failure during deletion is finished on a later run.
- A suspended person signing in with a passkey or a provider cancels nothing.
- Signing in by password, passkey, provider and second factor each cancels a deletion.
- Two admins cannot both leave.
