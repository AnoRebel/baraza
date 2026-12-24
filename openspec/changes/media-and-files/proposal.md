## Why

People share photos, videos and documents in Baraza and then cannot find them again. A file can only be reached by finding the message it came with, and a channel only ever shows its latest 100 messages. Somebody who has used up their space cannot see which of their files take it or remove any. An admin sees one total and nothing about what makes it up.

Files also load by themselves whether or not somebody is paying for the data.

## What Changes

- **Media and files, beside the conversation.** Every channel and direct chat gets a panel listing what was shared in it, filtered by type. Each file can take somebody to its message, or open a reply to it.
- **A conversation can be read back to its beginning.** Older messages load as somebody scrolls up, and going to an old message opens the conversation around it. Pins, search results and notifications that point at an old message now work too.
- **Blocking somebody hides their messages in channels**, as it was always meant to. Today it only stops their direct messages.
- **My files.** Everything a person has uploaded, largest first, with the space it takes and a way to delete it.
- **Admin storage.** What the baraza's space is used for, by channel and by person, with a way to remove files. An admin does not see the name or contents of files in conversations they are not in.
- **Automatic downloading is a choice**: always, not on mobile data, or never, with an exception for any one conversation. It is kept on each device.

## Capabilities

### Modified Capabilities

- `messaging/attachments`: listing files by conversation, by uploader and for the whole server; deleting one file; loading media only when the reader's choice allows.
- `messaging/channels`: reading a timeline in pages, and around one message.
- `platform/moderation`: no new requirement; the one about blocked people's messages in channels is met.
- `platform/operations`: storage broken down for admins, and removal recorded in the audit log.
- `clients/web`: the panel, the two pages and the downloading choice.

## Impact

- New read endpoints and one migration that adds indexes. No stored data changes shape.
- Web and desktop get all of it, since both are drawn from `packages/ui`.
- A plain-language pass over the rest of the interface is a separate change, after this one.
