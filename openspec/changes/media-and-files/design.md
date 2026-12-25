# Media and files

## What it is for

Three people, three questions about the same files:

| Who | Question | Where |
| --- | --- | --- |
| Anybody in a conversation | "Where is that photo from last month?" | A panel beside the conversation |
| Somebody low on space | "What of mine can go?" | **My files**, a page |
| An admin | "What is filling the disk?" | **Storage**, a page under Admin |

Success is finding an old file in a few seconds without knowing when it was sent, and freeing space without asking anybody for help.

**Not in this change:** folders, albums, uploading from the panel, searching inside documents, sharing a file into another conversation, listing links, and the plain-language pass over the rest of the interface.

**It has failed if** it becomes a way to see files somebody could not already open, or if an admin can use it to look into private conversations.

## Approaches

1. **A panel beside the conversation (chosen).** "Go to message" moves the conversation while the list stays open, so somebody can check several files in a row. It takes the place threads open in, so one of the two shows at a time. On a phone it fills the screen.
2. **A page for each conversation.** More room for a grid, but every "Go to message" leaves the list and every return loses the place in it.
3. **Building the list in the app from the messages it has.** No server work, but the app only holds recent messages, so old files, the ones people look for, would be missing.

My files and Storage are pages: neither has a conversation to sit beside.

## The conversation panel

```
┌ #general ─────────────── [files] ┬ Media and files ──────── ✕ ┐
│ Asha  Here is the poster         │ All  Photos  Videos        │
│       ┌────────┐                 │ Audio  Documents  Other    │
│       │ poster │                 │                            │
│       └────────┘                 │ December 2026              │
│ Juma  Looks good                 │ ┌──────┐ ┌──────┐ ┌──────┐ │
│                                  │ │poster│ │ team │ │ map  │ │
│                                  │ └──────┘ └──────┘ └──────┘ │
│                                  │ ▤ budget.pdf      240 KB ⋯ │
│                                  │   Asha · 12 Dec            │
└──────────────────────────────────┴────────────────────────────┘
```

- Opened from a button in the conversation's header, in channels and direct chats alike.
- Newest first, grouped by month, loading more on scrolling. Photos and videos are tiles; everything else is a row.
- Each file opens in the existing viewer. Its menu, also in the viewer, has **Go to message**, **Reply**, **Download**, and **Delete** where allowed.
- **Reply** opens the message's thread with the composer focused, because that is what a reply is here. A file that was itself sent in a thread opens that thread.
- Types: Photos (including GIFs), Videos, Audio (including voice notes), Documents (PDF, office documents, text, Markdown), Other. They group the kinds a message already shows, so the panel and the message never disagree about a file. A WebM file with sound and no picture counts as audio from now on; ones already uploaded stay under Videos.
- An empty list says so in terms of the filter: "No videos here yet."

What the conversation hides, the panel hides:

- Files on deleted or expired messages are gone.
- Files on messages whose timer starts when they are read, of either kind, are left out. Listing them would let somebody look without starting the timer.
- Files from people the reader has blocked are left out, as their messages will be (see Reading back).
- Media marked sensitive stays covered until uncovered.
- Files from another baraza that nobody here has opened yet show their name and size with a placeholder, and are copied when opened, as now.

## Reading back

The timeline gives the latest 100 messages and nothing older. It gains three ways to ask, all returning a page and whether there is more on each side:

- before a message, for scrolling up
- after a message, for scrolling back down from an old place
- around a message, for going to one

Scrolling up loads older messages and keeps the reader's place. **Going to** a message not on screen replaces the list with the page around it and shows a "Back to latest" button. While somebody is reading an old page, new messages raise a count on that button and are not added beneath a gap.

Edits are events of their own that come later, so a page of old messages carries the edits, deletions and reactions that apply to them. Otherwise an edited message would show its first wording.

**Blocking is completed here.** The moderation spec says somebody who blocks a person no longer sees their messages in shared channels, and that a moderator still sees everything. Today only direct messages are stopped. Since every timeline query changes in this step, channels, threads, live messages and the panel leave out blocked people's messages, except for somebody who moderates that channel. The blocked person is not told.

A message that no longer exists, or that the reader cannot see, says "That message is no longer here" and leaves the conversation where it was.

## My files

- Under Settings. The top shows space used, against the limit if there is one, using the same count the composer uses.
- Sorted by size, or by newest. The same type filters. Each row names the conversation it is in, with **Go to message** if the person is still in it.
- Delete one or several. The confirmation says how much space comes back, and that the message stays.
- The same file sent twice takes space once. Deleting one of two copies says that no space is freed until the other goes.
- The cover of an event is listed as "Event cover" and links to the event, where it can be changed. It is not deleted from here.
- Everything that counts towards the space is listed, so the list adds up to the total:
  - A file not sent yet says "Not sent yet" and can be deleted.
  - A file in a scheduled message says so and links to it. It is deleted by changing that message.
  - A file on a message that disappears once read shows its size and type only, with no preview and no way to open it. It can be deleted.
  - Uploads still in progress are one line with their total.
- Somebody can delete their own files from a conversation they have left. The page then names the conversation only if they can still see it.

## Deleting one file

- The file goes; the message, its words and its other files stay. In its place the message says "Photo removed", or the matching type.
- The message is signed, so its description of the file cannot be rewritten: the file's name stays in the record and the interface does not show it.
- It happens on this baraza only. In a channel shared with others, the confirmation says "Other barazas may keep their copy." It does not promise more, because deleting the message does not always reach them either: that travels only from the baraza hosting the channel.
- Whoever may delete the message may delete its file: the uploader, and anybody with `message.delete.any` there.

## Admin storage

- Under Admin, for anybody with `server.configure`. It shows the total against the limit, then two lists, largest first: conversations and people. Choosing one lists its files.
- The page is about shared files, and says that previews, profile pictures and backups are not counted, with a link to Backups.
- Files in conversations the admin is a member of show normally, except on messages that disappear once read and somebody else's not sent yet, which show as hidden ones do. An event's cover shows normally. In those conversations a file on a message that disappears can be removed from here only once the admin has seen the message.
- Elsewhere a file shows its size, type, date, uploader and conversation, and "Name hidden" for the rest. The name, caption and preview are left out of the server's answer, not hidden by the page. A direct chat is named by the people in it.
- The rule is membership, the one downloading already uses. `server.administer` does not lift it.
- Removing files needs `message.delete.any` for the whole baraza as well. It asks for a reason and records who, what size, which conversation and the reason in the audit log. The log never holds a name the admin could not see.
- The per-person and per-conversation sums can add up to more than the total, because a file sent twice is stored once. The page says so.

## Downloading automatically

One setting, in Settings and on each device: **Download photos and media automatically**

- Always
- Not on mobile data (the default)
- Never

A conversation's own menu offers the same three and "Use my setting".

- When it does not download, a photo, GIF, video, audio or link preview is a box of the right size with its name, size and a Download button. Pressing it loads that one. Nothing is fetched before, small previews included.
- Files somebody chose to open, avatars and emoji are not affected.
- The app knows about mobile data only where the browser says so. Where it does not, which includes Safari, Firefox and the Linux app, the default downloads as Always does, and the setting says "This device can't tell when it is on mobile data."
- A device asking to save data counts as mobile data.
- It is kept on the device, so a phone and a laptop can differ, and signing in elsewhere starts from the default.

## For the builder

- One listing query with three scopes (conversation, uploader, everything), so visibility rules live in one place. Page by date and id, or by size and id, not by offset. New indexes on `attachments` for each order; number the migration above the highest on `dev`.
- One composable decides whether media may load, and every place that draws media asks it: messages, threads, the viewer, link previews and the panel.
- `components/ChatRoom.vue` is over 2,000 lines. The timeline's loading moves out into a composable as part of this, because paging would otherwise make it worse.
- Removing a file must keep the existing rule that stored bytes go only when nothing else points at them.
- Every new control works by keyboard and is announced, and every string ships in English and Swahili.

## Calls made here

These were not discussed, and are easy to change now:

1. The default for downloading is "Not on mobile data" rather than today's "Always".
2. Deleting a file keeps its message.
3. An admin must give a reason for removing a file.
4. Files on messages that disappear once read are not in the panel, and cannot be opened from the two pages.
5. Links are not a type in this version.
6. Blocking is completed as part of step 1 rather than on its own.
7. Deleting a file does not reach other barazas.

## Order of work

1. Reading back, going to an old message, and hiding blocked people's messages.
2. Listing files, and the panel.
3. Downloading automatically.
4. My files, and deleting one file.
5. Admin storage.

Each step works and can be released without the ones after it.
