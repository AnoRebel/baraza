# Media and Files Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let people find, open, answer and delete the files in their conversations, read a conversation back to its beginning, and choose when media downloads.

**Architecture:** The server gains a paged way to read messages and one file listing with three scopes (conversation, uploader, everything). The interface moves the timeline's loading out of `ChatRoom.vue` into a composable, adds a panel beside the conversation and two views, and asks one composable whether media may load. Both apps get it, since both draw `packages/ui`.

**Tech Stack:** Go 1.27.5, Echo, sqlc, PostgreSQL; Nuxt 4, Vue 3, VueUse, Vitest, Playwright.

**Spec:** [design.md](design.md)

## Global Constraints

- Work on branch `media-and-files`. Never commit `openspec/config.yaml` or `.agents/`.
- Commit messages describe the software in plain sentences: no task numbers, no tool references, no `Co-Authored-By` or session trailers. Never `--no-verify`.
- Migrations are numbered above the highest on `dev`, which is 000452 today; check again before merging. Every `.up.sql` has a `.down.sql`.
- After changing a query: `cd server && sqlc generate`. After changing a handler's request or response: `go generate ./internal/httpapi`, and give each new route an entry in `internal/httpapi/documentation.go`.
- Go uses the standard library `uuid` package, where `uuid.Nil()` is a function.
- Interface text ships in `packages/ui/locales/en.json` and `sw.json` together, in plain words. A server is a "baraza" in both, a channel is "kijiwe" in Swahili, and "room" is never shown.
- Interface code uses VueUse, date-fns and the components in `packages/ui/app/components/ui`. Every control works by keyboard and has a name a screen reader can say.
- File access is by membership (`rooms.RequireMembership`), as downloading is today. `server.administer` does not lift it.
- Stored bytes go only when nothing else points at them: delete through `attachments.Service.Delete`, never with a query alone.
- Go tests need `BARAZA_TEST_DATABASE_URL`; its value is in `.env.example`.

**Checks that end every task:** `cd server && go vet ./... && golangci-lint run && go test ./...` for server work; `bun run typecheck && bun run lint && bun run test && bun run --filter=@baraza/ui test` for interface work.

## Review Focus

1. A channel whose latest 100 events are mostly edits: the first page must still be full of messages (Task 1).
2. Two files stored in the same instant: paging must neither skip nor repeat one (Task 5).
3. Somebody scrolls up while new messages arrive: their place must not move, and nothing may be missing between the old page and the new messages (Task 3).
4. A person removed from a channel while the panel is open: the next page is refused and the panel says so rather than showing an empty list (Task 6).
5. Somebody blocks a person who also moderates: deletions that person makes must still take effect for the blocker (Task 2).

---

## Step 1 of the design: reading back

### Task 1: Read messages in pages

**Files:**
- Create: `server/internal/db/migrations/000453_message_pages.{up,down}.sql`, `server/internal/rooms/pages.go`, `server/internal/httpapi/messagepages.go`, `server/internal/httpapi/message_pages_api_test.go`
- Modify: `server/internal/db/queries/threads.sql`, `routes.go`, `documentation.go`, `reactionroutes.go` (`handleRoomReactions`)

**Interfaces — produces:**

```go
// rooms/pages.go. At most one of Before, After and Around is set; none means the latest.
type PageRequest struct {
	Before, After int64  // sequences
	Around        string // an event ID
	Limit         int32  // 1 to 100, 100 when unset
}
type Page struct {
	Messages []dbgen.Event // oldest first, edits, updates and deletions left out
	Changes  []dbgen.Event // the message.edited, message.updated and message.deleted that apply to Messages, by sequence
	HasOlder, HasNewer bool
	Latest   int64 // the channel's last sequence, where live delivery resumes
}
func (s *Service) Messages(ctx context.Context, roomID, readerID uuid.UUID, ask PageRequest) (Page, error)
```

`GET /api/rooms/:id/messages?before=&after=&around=&limit=` answers `{messages, changes, hasOlder, hasNewer, latest}`; the two lists are `messageResponse`, built by `messagesFor`. `GET /api/rooms/:id/reactions` also accepts up to 100 repeated `event=` parameters and answers for those. `/timeline` stays as it is, for applications already using it.

- [ ] **Step 1: Write the failing tests** in `message_pages_api_test.go`, using `newTestAPI`, `makeRoom` and `registerAndSignIn`:
  - `TestTheLatestPageIsFullOfMessages`: send 120 messages and edit the last one 60 times; the page has 100 messages, `hasOlder` true, `hasNewer` false, and `latest` is the last edit's sequence.
  - `TestReadingBackReachesTheBeginning`: from 250 messages, follow `before` with the first message's sequence until `hasOlder` is false; the 250 IDs come back once each, in order.
  - `TestAnOldPageCarriesLaterEdits`: edit message 1 after sending 150 more; the page holding it has that edit in `changes`.
  - `TestAPageAroundAMessage`: from 250, `around` message 120 includes it, with `hasOlder` and `hasNewer` true.
  - `TestAPageAroundAMessageThatIsNotThere`: 404 for an unknown ID, for one in another channel, and for a reply.
  - `TestAPageAsksOneThing`: 400 when two of `before`, `after`, `around` are given, or `limit=0`.
  - `TestAPrivateChannelsPagesAreRefused`: a stranger gets the status `/timeline` gives them.
- [ ] **Step 2: Run them.** `cd server && go test ./internal/httpapi -run 'Page|ReadingBack'`. Expected: FAIL with 404 or 405.
- [ ] **Step 3: Write the migration:** one index, `events_refers_to_idx ON events ((COALESCE(content->>'replaces', content->>'updates', content->>'redacts'))) WHERE type IN ('message.edited','message.updated','message.deleted')`.
- [ ] **Step 4: Implement** `Service.Messages`, its queries and the handler. Fetch one row more than asked to learn `hasOlder` and `hasNewer`. Around takes half the limit on each side. The queries keep `thread_root_id IS NULL`.
- [ ] **Step 5: Run the tests again.** Expected: PASS. Then the server checks.
- [ ] **Step 6: Commit** "Let a conversation be read in pages".

### Task 2: Hide blocked people's messages

**Files:**
- Modify: `server/internal/db/queries/{threads,search,pins,moderation}.sql`, `server/internal/rooms/{pages,messages,threads}.go`, `server/internal/realtime/hub.go`, `server/internal/httpapi/realtime.go`, `server/internal/notify/notify.go`, and the handlers that call them
- Test: `server/internal/httpapi/blocking_api_test.go`, `server/internal/realtime/hub_test.go`

**Interfaces — produces:**

```go
// hideFrom reports whether a reader's blocks apply in a channel: false for somebody
// who holds message.delete.any there, and in direct chats.
func (s *Server) hideFrom(c *echo.Context, room dbgen.Room) bool
// Publish skips the people in except.
func (h *Hub) Publish(ctx context.Context, roomID uuid.UUID, frame Frame, except ...uuid.UUID)
```

`PageRequest` gains `HideBlocked bool`; `Thread` and `Timeline` gain the same as a last parameter.

Rules:
- Only `message.sent` is hidden, by `sender_id` in the reader's `user_blocks`. Deletions, edits and call lines pass, so a blocked moderator's deletion still works; the interface ignores a change to a message it does not have.
- Hidden from: pages, `/timeline`, threads, reply counts, live delivery, replay after a reconnection, unread counts, search, the pinned list, and notifications.
- A direct chat keeps its history. Blocking already stops new messages there.

- [ ] **Step 1: Write the failing tests** in `blocking_api_test.go`. Asha blocks Juma; both are in a channel with Neema, who holds `message.delete.any`:
  - `TestABlockedPersonsMessagesAreNotShown`: Juma's message is missing for Asha from `/messages`, `/timeline`, a thread and its reply count, search, pins and unread counts; it is present for Juma, and for Neema after Neema blocks Juma too.
  - `TestABlockedPersonsMessageIsNotDelivered`: over a live connection Asha receives Neema's message and not Juma's, and the same after reconnecting from an earlier sequence.
  - `TestABlockedModeratorsDeletionStillApplies`: Asha blocks Neema; Neema deletes a message; Asha's page shows it removed.
  - `TestBeingBlockedIsNotDisclosed`: Juma's responses are byte for byte the same before and after, apart from times.
  - `TestABlockedPersonsMentionIsQuiet`: Juma writes `@asha`; Asha gets no notification.
- [ ] **Step 2: Run them.** `go test ./internal/httpapi -run Block`. Expected: FAIL, Juma's message is shown.
- [ ] **Step 3: Implement.** `publishEvent` and `deliverAnnounced` share one helper that finds the channel's members who block the sender (`ListBlockersInRoom :many`) and leaves out those who moderate there.
- [ ] **Step 4: Run the tests,** then the server checks. Expected: PASS.
- [ ] **Step 5: Commit** "Hide blocked people's messages in channels".

### Task 3: Scroll back, and go to an old message

**Files:**
- Create: `packages/ui/app/composables/useTimeline.ts`, `useTimeline.test.ts`
- Modify: `packages/ui/app/components/ChatRoom.vue`, `packages/ui/app/composables/{useRooms,useReactions}.ts`, `packages/types/src/rooms.ts`, both locales
- Test: `apps/web/tests/reading-back.spec.ts`

**Interfaces — produces:**

```ts
// packages/types
export interface MessagePage {
  messages: Message[]; changes: Message[];
  hasOlder: boolean; hasNewer: boolean; latest: number;
}
// useRooms
messages(roomId: string, ask?: { before?: number; after?: number; around?: string }): Promise<MessagePage>
// useTimeline(roomId: Ref<string>)
{ events: Ref<Message[]>; hasOlder: Ref<boolean>; hasNewer: Ref<boolean>; loadingMore: Ref<boolean>;
  waiting: Ref<number>; // new messages held back while an old page is shown
  latest(): Promise<number>; older(): Promise<void>; newer(): Promise<void>;
  around(eventId: string): Promise<boolean>; // false when it is not there
  receive(event: Message): boolean }
```

`ChatRoom` exposes `jumpTo(eventId: string): Promise<void>`, which the panel uses.

- [ ] **Step 1: Write the failing unit tests** for `useTimeline`:
  - `older` puts a page before what is there, without repeating an ID.
  - `around` replaces what is there and reports `hasNewer`.
  - While `hasNewer`, `receive` of a `message.sent` adds to `waiting`, not to `events`; an edit or deletion is still applied.
  - `newer` reaching the end sets `hasNewer` false and `waiting` 0, and nothing received meanwhile is missing.
  - `latest` clears `waiting`.
- [ ] **Step 2: Run them.** `bun run --filter=@baraza/ui test useTimeline`. Expected: FAIL, no such module.
- [ ] **Step 3: Implement `useTimeline`** and move `ChatRoom`'s loading onto it. Subscribe to live delivery from `latest`, not from the last message shown. `useLastSeen` keeps only the latest page. Ask for reactions by the events shown.
- [ ] **Step 4: Load on scroll** with `useInfiniteScroll` at both ends. When adding above, keep the reader's place by restoring the distance from the bottom.
- [ ] **Step 5: Change `jumpTo`** to try, in order: the loaded list, the thread the message is in, `around`. If none has it, say `room.messageGone` through `useNotice` and leave the view where it was. Show a "Back to latest" button while `hasNewer`, with the `waiting` count.
- [ ] **Step 6: Add the words:** `room.messageGone` "That message is no longer here", `room.backToLatest` "Back to latest", `room.newWaiting` "{count} new", `room.beginning` "This is the beginning of the conversation".
- [ ] **Step 7: Write `reading-back.spec.ts`** against a channel of 250 messages: scrolling up reaches the first with the message being read staying in view (within 4 px); a search result for message 10 opens on it; "Back to latest" returns; a message arriving meanwhile shows as "1 new".
- [ ] **Step 8: Run** the interface checks and `bunx playwright test reading-back messaging message-actions reconnection` in `apps/web`. Expected: PASS.
- [ ] **Step 9: Commit** "Read a conversation back to its beginning".

## Step 2 of the design: the panel

### Task 4: Know what type a file is

**Files:**
- Create: `server/internal/attachments/kind.go`, `kind_test.go`
- Modify: `server/internal/attachments/detect.go`, `server/internal/httpapi/attachmentroutes.go`

**Interfaces — produces:**

```go
// Kind moves here from httpapi.attachmentKind, unchanged in what it answers.
func Kind(contentType, filename string) string
type Group string // "photos", "videos", "audio", "documents", "other"
func GroupOf(kind string) Group
```

`image` is photos; `video` videos; `audio` audio; `pdf`, `document`, `markdown`, `text` and `code` documents; `archive` and `file` other.

- [ ] **Step 1: Write the failing tests:** `TestGroups` covers every kind above, plus `image/svg+xml` as other and an `application/zip` named `a.docx`, whose group must match the kind its message shows. `TestAWebMWithoutAPictureIsAudio` uses two small fixtures made with `ffmpeg` and kept in `testdata`: Opus only gives `audio/webm`, VP8 with Opus gives `video/webm`.
- [ ] **Step 2: Run them.** `go test ./internal/attachments -run 'Group|WebM'`. Expected: FAIL.
- [ ] **Step 3: Implement.** For `video/webm`, `DetectType` answers `audio/webm` when the head names an `A_` codec and no `V_` codec. A track list beyond the detection window stays video.
- [ ] **Step 4: Run the server checks.** Expected: PASS.
- [ ] **Step 5: Commit** "Tell a voice recording from a video".

### Task 5: List files

**Files:**
- Create: `server/internal/db/migrations/000454_file_listing.{up,down}.sql`, `server/internal/attachments/listing.go`, `server/internal/httpapi/filelisting.go`, `files_listing_api_test.go`
- Modify: `server/internal/db/queries/attachments.sql`, `routes.go`, `documentation.go`

**Interfaces — produces:**

```go
type Listing struct {
	RoomID, UploaderID *uuid.UUID // the scope; neither means everything
	ReaderID    uuid.UUID
	HideBlocked bool
	// Panel leaves out files not on a readable message, and those on messages
	// whose timer starts when read.
	Panel  bool
	Group  Group // empty for all
	BySize bool  // largest first; otherwise newest first
	After  string // the cursor from the previous page
	Limit  int32  // 1 to 100, 50 when unset
}
type Listed struct {
	Attachment
	EventID, ThreadRoot string
	State  string // "sent", "unsent", "scheduled", "disappearing", "cover"
	Copies int64  // how many of the uploader's files share its bytes
}
func (s *Service) List(ctx context.Context, ask Listing) (files []Listed, next string, err error)
```

`GET /api/rooms/:id/files?type=&after=&limit=` answers `{files, next}`. Each file is an `attachmentResponse` with `eventId`, `threadRoot`, `sender`, `senderName`, `createdAt` and `mayDelete`.

- [ ] **Step 1: Write the failing tests:**
  - `TestAConversationsFilesNewestFirst`, across three pages, with every file given the same `created_at`: each appears once.
  - `TestFilesByType`: one file of each group, and each filter returns exactly its own.
  - `TestWhatTheConversationHidesTheListHides`: files on a deleted message, an expired one, a `once_seen` one, an `after_seeing` one, a blocked person's, and an unsent one are all missing; one on an `after_sending` message is present.
  - `TestAFileInAThreadNamesItsThread`.
  - `TestFilesNeedMembership`: a non-member of a public channel is refused with the status downloading gives.
  - `TestAFileFromElsewhereIsListedBeforeItIsCopied`: `held` is false, and listing fetches nothing.
- [ ] **Step 2: Run them.** `go test ./internal/httpapi -run 'Files'`. Expected: FAIL.
- [ ] **Step 3: Write the migration:** indexes on `attachments` over `(room_id, created_at DESC, id DESC)`, `(room_id, size_bytes DESC, id DESC)`, `(uploader_id, created_at DESC, id DESC)` and `(uploader_id, size_bytes DESC, id DESC)`.
- [ ] **Step 4: Implement.** One query. The type filter takes its content types and file endings as array parameters from the same Go lists `Kind` uses, so the two cannot drift. The cursor is base64url of the sort value (microseconds or bytes) and the ID; one that does not parse is a 400.
- [ ] **Step 5: Run the server checks.** Expected: PASS.
- [ ] **Step 6: Commit** "List the files shared in a conversation".

### Task 6: The panel

**Files:**
- Create: `packages/ui/app/composables/useFiles.ts`, `packages/ui/app/components/{FilesPanel,FileTile,FileRow,FileTypeFilter}.vue`, `packages/ui/app/lib/files.ts`, `files.test.ts`
- Modify: `ChatRoom.vue`, `AttachmentViewer.vue`, `AttachmentList.vue`, `packages/types/src/rooms.ts`, both locales
- Test: `apps/web/tests/files.spec.ts`

**Interfaces — produces:**

```ts
export type FileGroup = "photos" | "videos" | "audio" | "documents" | "other";
export interface SharedFile extends Attachment {
  eventId: string; threadRoot?: string; sender: string; senderName?: string;
  createdAt: string; mayDelete: boolean;
}
// useFiles(path: Ref<string>), used by the panel and both views in later tasks
{ files: Ref<SharedFile[]>; group: Ref<FileGroup | null>; loading: Ref<boolean>;
  failure: Ref<string | null>; done: Ref<boolean>; more(): Promise<void>; reload(): Promise<void> }
// lib/files.ts
byMonth(files: SharedFile[], locale: string): { month: string; files: SharedFile[] }[]
readableSize(bytes: number): string // moved out of AttachmentList.vue
```

`FilesPanel` takes `roomId` and emits `close`, `go(eventId)` and `reply(rootId)`. A tile or row takes `file` and emits `open`, `go`, `reply`, `download` and `remove`.

- [ ] **Step 1: Write the failing unit tests** for `byMonth` (a file at 00:30 on 1 December, Dar es Salaam time, is in December) and `readableSize`.
- [ ] **Step 2: Implement** the library, composable and components. The panel takes `ThreadPanel`'s place and motion: opening one closes the other. Below `md` it fills the screen. Move focus into it on opening and back to its button on closing; Escape closes it.
- [ ] **Step 3: Add the header button** (`Files` icon, "Media and files") for channels and direct chats, shown to members.
- [ ] **Step 4: Wire the actions.** Go to message calls `jumpTo`; on a phone it closes the panel first. Reply opens the thread at `threadRoot ?? eventId` with the composer focused. The viewer's menu has the same items.
- [ ] **Step 5: Add the words:** `files.title` "Media and files"; `files.type.*` All, Photos, Videos, Audio, Documents, Other; `files.empty.*` "Nothing shared here yet", "No photos here yet" and so on; `files.goToMessage` "Go to message"; `files.notMember` "You are no longer in this conversation".
- [ ] **Step 6: Write `files.spec.ts`:** share a photo, a PDF and an audio file, and one photo in a thread; the filters show each; Go to message lands on it with 150 messages sent after it; Reply focuses the thread's composer; a thread's photo opens its thread; removed from the channel, the person sees the "no longer in" line; the panel passes the accessibility check, open and empty, at phone and desktop widths.
- [ ] **Step 7: Run** the interface checks and `bunx playwright test files accessibility keyboard`. Expected: PASS.
- [ ] **Step 8: Commit** "Show the media and files shared in a conversation".

## Step 3 of the design: downloading

### Task 7: Choose when media downloads

**Files:**
- Create: `packages/ui/app/composables/{useConnection,useMediaLoading}.ts`, `useMediaLoading.test.ts`, `packages/ui/app/components/MediaPlaceholder.vue`, `MediaLoadingSettings.vue`
- Modify: `useCall.ts` (use `useConnection`), `AttachmentList.vue`, `AttachmentViewer.vue`, `LinkPreview.vue`, `FileTile.vue`, `TimelineMessage.vue`, `useMessageContext.ts`, `lib/conversationmenu.ts`, `useConversationMenu.ts`, `pages/settings.vue`, both locales
- Test: `apps/web/tests/media-loading.spec.ts`

**Interfaces — produces:**

```ts
export type MediaLoading = "always" | "not-mobile" | "never";
useConnection(): { metered: ComputedRef<boolean>; tells: ComputedRef<boolean> } // tells: whether this browser reports the connection's type
useMediaLoading(): {
  choice: Ref<MediaLoading>;                                  // default "not-mobile"
  forRoom(roomId: string): MediaLoading | null;               // null: use my setting
  setForRoom(roomId: string, choice: MediaLoading | null): void;
  mayLoad(roomId: string | undefined, key: string): boolean;  // key: an attachment ID or a link
  allow(key: string): void }                                  // the Download button, until reload
```

Kept in `localStorage` as `baraza.media.loading` and `baraza.media.loading.rooms`, through `useLocalStorage` with `writeDefaults: false`.

- [ ] **Step 1: Write the failing unit tests:** the default loads on Wi-Fi, and not when `type` is `cellular` or `saveData` is true; it loads when the browser reports nothing; "never" stops everything until `allow`; a conversation's own choice wins over the general one; clearing it goes back; a stored value that is not one of the three counts as the default.
- [ ] **Step 2: Implement** both composables; `useCall`'s `metered` becomes `useConnection().metered`.
- [ ] **Step 3: Draw the placeholder** where `mayLoad` is false: a box of the media's own shape with name, size and "Download". Nothing is requested before it is pressed: no preview, no audio or video metadata, no link card. A sensitive file stays covered, and uncovering it counts as asking.
- [ ] **Step 4: Add the setting** to Settings → Appearance and the four choices to the conversation menu. Words: "Download photos and media automatically"; "Always", "Not on mobile data", "Never", "Use my setting"; and, when `tells` is false, "This device can't tell when it is on mobile data."
- [ ] **Step 5: Write `media-loading.spec.ts`:** with "Never", open a channel holding a photo, GIF, video, audio file and link, then its files panel, recording requests: none go to `/api/attachments/` or the link preview endpoint. Press Download on the photo: only that photo is requested. Set this conversation to "Always": everything loads, and another conversation still does not.
- [ ] **Step 6: Run** the interface checks and `bunx playwright test media-loading files calls`. Expected: PASS.
- [ ] **Step 7: Commit** "Let people choose when photos and media download".

## Step 4 of the design: My files

### Task 8: Delete one file

**Files:**
- Create: `server/internal/httpapi/filedeletion.go`, `file_deletion_api_test.go`
- Modify: `server/internal/audit/audit.go`, `server/internal/realtime/hub.go`, `roomroutes.go` (`messageResponse`, `withAttachments`), `routes.go`, `documentation.go`, `packages/types/src/rooms.ts`, `useTimeline.ts`, `TimelineMessage.vue`, `FilesPanel.vue`, `AttachmentViewer.vue`, `useFiles.ts`, both locales

**Interfaces — produces:**
- `DELETE /api/attachments/:id` answers `{freedBytes}`. The uploader may, whether or not they are still in the conversation, and so may a member with `message.delete.any` there. Refusals: 404 for a file the person cannot see and did not upload; 409 with `code` `file_scheduled` or `file_is_cover`.
- `func (s *Server) removeFile(ctx context.Context, file *attachments.Attachment) (freed int64, err error)`, which Task 10 uses.
- `messageResponse.RemovedFiles []string` (`removedFiles`): the group of each file the message's content describes whose digest is no longer among its attachments.
- Live frame `FrameFileRemoved = "file.removed"` with `{eventId, attachmentId, group}`. It reaches this node's connections; anybody else sees it on their next load.
- `audit.ActionFileRemoved = "file.removed"`, recorded when somebody else's file is removed: actor, uploader, size, conversation. Never the name.

- [ ] **Step 1: Write the failing tests:** the message and its other file stay and `removedFiles` is `["photos"]`; downloading the deleted file is 404; with the same bytes sent twice, the first deletion answers `freedBytes: 0` and the second the size; a stranger gets 404 and a member without the permission 403; an uploader who left may; a scheduled file and an event's cover answer 409; a moderator's removal is in the audit log without the file's name.
- [ ] **Step 2: Run them.** `go test ./internal/httpapi -run FileDelet`. Expected: FAIL.
- [ ] **Step 3: Implement the server,** then the interface: Delete in the panel, the viewer and a message's file menu where `mayDelete`. The confirmation says "This frees {size}. The message stays.", or "You sent this file more than once, so no space is freed until the other copies go." In a channel shared with others it adds "Other barazas may keep their copy." In the message's place: "Photo removed", "Video removed", "Audio removed", "Document removed", "File removed".
- [ ] **Step 4: Run** both sets of checks and `bunx playwright test files message-actions`. Expected: PASS.
- [ ] **Step 5: Commit** "Delete one file and keep its message".

### Task 8b: Replies of deleted messages

**Today:** a deleted thread root keeps its placeholder ("This message was removed"), its "N replies" button and its thread, which still takes replies. That stays. Deleted replies still count in the total and as unread, and the question before deleting says nothing of replies.

**Files:**
- Modify: `server/internal/db/queries/threads.sql` (`CountThreadReplies`, `ListThreadSummaries`, `ListRoomThreadSummaries`), `server/internal/rooms/messages.go` or a new file beside it, `server/internal/httpapi/roomroutes.go` (`handleDeleteMessage`), `documentation.go`, `packages/ui/app/composables/useRooms.ts`, `ChatRoom.vue` (`confirmDelete`, `remove`), `ThreadPanel.vue` (`replyCount`), both locales
- Test: beside the existing thread and deletion checks in `server/internal/httpapi`; `apps/web/tests/message-actions.spec.ts`

**Behaviour:**
1. Deleting a message leaves its replies, and the thread stays open to new ones.
2. A deleted or expired reply counts in neither the total, the unread count nor the time of the last reply. Its placeholder stays in the thread. With no replies left that count, the replies button under the message goes. `ThreadPanel` counts the same way, and says "No replies yet" only when the thread shows nothing at all.
3. The question before deleting a message with replies adds "Its reply will stay." or "Its {count} replies will stay." Swahili: "Jibu lake litabaki." and "Majibu yake {count} yatabaki."
4. Somebody with `message.delete.any` in that channel also gets a checkbox, off by default, "Delete the replies too" ("Futa na majibu yake pia"), in that question, when the message is a thread's root with replies. While it is on, the sentence in 3 is not shown.

**Interfaces — produces:**
- `DELETE /api/rooms/:id/messages/:eventId?replies=true` (use the route as it is now, with this query parameter). Without `message.delete.any` there: 403, and nothing is deleted, even for the root's own author. For a message that is itself a reply: 400.
- Each reply goes exactly as one deleted by itself: redacted, its files deleted through `attachments.Service`, out of the search index, a deletion event written and sent live and to other barazas, or redacted only here on a replica. Share that code; do not copy it.
- Replies go before the root, already deleted ones are skipped, and a failure half way answers an error with the root still there, so the same request can be made again.
- One audit entry for the thread, with the number of replies removed and never any text, rather than one per reply.

- [ ] **Step 1: Write the failing tests:** counts and unread leave out a deleted reply; with every reply deleted there is no summary; a deleted root still takes a reply; the author without the permission is refused with `replies=true` and nothing is gone; a moderator's removal takes every reply, its files and its search entry; repeating it is harmless; one audit entry. In the browser: the sentence in the question, the checkbox only for a moderator, by keyboard, and the replies button going.

- [ ] **Step 2: Implement, run every check, and commit** "Leave deleted replies out of the count, and let moderators delete a whole thread".

### Task 9: My files

**Files:**
- Create: `packages/ui/app/components/MyFiles.vue`
- Modify: `server/internal/httpapi/filelisting.go`, `files_listing_api_test.go`, `routes.go`, `documentation.go`, `packages/ui/app/pages/settings.vue` (a "Files" tab, `?tab=files`), `MessageComposer.vue` (its space line links there), `packages/types/src/rooms.ts`, both locales
- Test: `apps/web/tests/my-files.spec.ts`

**Interfaces — produces:** `GET /api/me/files?sort=size|newest&type=&after=&limit=` answers `{files, next, used, limit, uploading: {count, bytes}}`. Each file adds `state`, `copies` and `room` (`{id, name, kind}`, or null when the person can no longer see it). A file whose state is `disappearing` comes without name, caption, URLs or preview. `used` is `Server.usedBy`, the composer's figure.

- [ ] **Step 1: Write the failing tests:**
  - `TestMyFilesAddUpToWhatIUse`: a sent file, an unsent one, a scheduled one, a disappearing one, a cover, one sent twice, and an upload in progress; the sizes, counting shared bytes once, plus `uploading.bytes` equal `used`.
  - `TestADisappearingFileDoesNotSayWhatItIs`.
  - `TestMyFilesAfterLeaving`: a private channel's `room` is null, and the file can still be deleted.
- [ ] **Step 2: Implement the server.** Expected: PASS.
- [ ] **Step 3: Build the tab:** space used against the limit; sort and type filters; rows from `FileRow` with a checkbox; Go to message where the person is still in the conversation; "Not sent yet", "In a scheduled message" (opens it) and "Event cover" (opens the event), the last two without a checkbox. Deleting several shows one confirmation with the total freed, says which could not be deleted, and keeps those selected.
- [ ] **Step 4: Write `my-files.spec.ts`:** the largest is first; deleting two updates the space used and the composer's line; the tab passes the accessibility check.
- [ ] **Step 5: Run** both sets of checks. Expected: PASS.
- [ ] **Step 6: Commit** "Show people the files they have shared and the space they take".

## Step 5 of the design: admin storage

### Task 10: Storage for admins

**Files:**
- Create: `server/internal/httpapi/adminstorage.go`, `admin_storage_api_test.go`, `packages/ui/app/pages/storage.vue`, `packages/ui/app/composables/useStorage.ts`
- Modify: `server/internal/db/queries/attachments.sql`, `routes.go`, `documentation.go`, `packages/ui/app/pages/admin.vue` (its attachments figure links there), the admin navigation beside `/audit`, `packages/types/src/server.ts`, both locales
- Test: `apps/web/tests/storage.spec.ts`

**Interfaces — produces:**
- `GET /api/admin/storage?by=conversation|person&offset=&limit=` answers `{used, limit, rows: [{id, name, kind?, people?, bytes, files}], more}`, largest first. A direct chat has `people` instead of `name`. Needs `server.configure`.
- `GET /api/admin/storage/files?conversation=|person=&sort=&type=&after=&limit=` answers `{files, next}`. For a conversation the admin is not in, and for a disappearing message, a file has `hidden: true` and no name, caption, URLs or preview.
- `POST /api/admin/storage/remove` with `{ids, reason}`, at most 100 IDs, answers `{freedBytes, refused: [{id, code}]}`. Needs `server.configure` and a server-wide `message.delete.any`, and a reason of 1 to 500 characters.

- [ ] **Step 1: Write the failing tests:**
  - `TestAnAdminDoesNotSeeNamesOutsideTheirConversations`: with `server.administer` and no membership, neither the file's name nor its caption appears anywhere in the response body, and downloading it is still refused.
  - `TestStorageIsLargestFirst`, by conversation and by person, with a file sent twice in one conversation counted once.
  - `TestRemovingFilesNeedsBothPermissions` and `TestRemovingFilesNeedsAReason`.
  - `TestARemovalIsRecorded`: one audit entry per file with actor, uploader, size, conversation and reason; the file's name is in none of them.
- [ ] **Step 2: Run them.** `go test ./internal/httpapi -run 'Storage|Removing|Removal|AnAdminDoesNot'`. Expected: FAIL.
- [ ] **Step 3: Implement the server,** using `removeFile` and the listing from Task 5.
- [ ] **Step 4: Build the page:** the total against the limit; two tabs, Conversations and People; choosing a row lists its files with the same filters. "Name hidden" explains itself: "You are not in this conversation, so its files are not shown to you." Under the totals: "A file sent twice is stored once, so these can add up to more than the total." and "Previews, profile pictures and backups are not counted.", with a link to Backups. Removal asks for the reason in the confirmation.
- [ ] **Step 5: Write `storage.spec.ts`:** an admin outside a private channel sees its size and "Name hidden", removes a file with a reason, and finds it in the audit log; the page passes the accessibility check.
- [ ] **Step 6: Run** both sets of checks. Expected: PASS.
- [ ] **Step 7: Commit** "Show admins what the baraza's storage is used for".

### Task 10b: A message read live counts as seen

**The fault:** a message set to go "a set time after each person reads it" waits until every other member has a row in `message_views`. Those rows are written only when a page of messages is answered (`messagesFor`, `server/internal/httpapi/roomroutes.go`). Somebody who has the conversation open and reads the message as it arrives gets none, so the timer does not start until they load the conversation again. "Once everyone has read it" goes by the read mark and is right already.

**Files:**
- Modify: `server/internal/db/queries/lifetimes.sql`, `server/internal/moderation/lifetimes.go`, `server/internal/httpapi/roomroutes.go` (`messagesFor`), `threadroutes.go` (the two read marks), `lifetimeroutes.go`, `adminstorage.go`, `eventroutes.go` (`handleSetEventCover`), `attachmentroutes.go` (`handleMarkSensitive`), `packages/ui/app/components/StoredFiles.vue`
- Test: beside the existing checks of each, `apps/web/tests/storage.spec.ts`

**First, a separate commit: whose unsent file it is**
1. An event's cover may be set only to an image the person setting it uploaded, one already sent in that conversation, or the present cover. Any other id answers as an unknown one.
2. Marking a file sensitive answers for somebody else's unsent file exactly as for an unknown id.

**Then, behaviour:**
1. A message counts as seen by a member when it was shown to them: on a page of messages, as today, or when it arrived live and the reader got to it. A read mark by itself proves nothing, because opening a conversation moves the mark past older unread messages that were never sent to that reader.
2. When the page moves a read mark, in the channel or in a thread, it sends with it the ids of the messages it is showing that arrived live and have not been reported yet. The server records a view of each for that member, whatever the message's lifetime, as a page does. Ids outside that conversation, or that thread for a thread's mark, are passed over. At most 500 in one request. A mark without ids, as older apps send, records no views.
3. The first view stays: nothing moves an existing `seen_at`.
4. The time after seeing starts at the later of the last member's first view and the moment the message was first given a lifetime, so a lifetime set after everybody has read the message gives them the whole time. Replacing a lifetime never starts it again.
5. A thread's mark moves only when the reader is at the end of the thread, as the channel's does.
6. A page of messages records its views before it is answered, in one statement and with a short time limit of its own. If that fails, the page is still answered and the failure logged.
7. In the storage list, a hidden file on a message that disappears, in a conversation the admin is in, comes with an empty `id` and no checkbox until that admin's view of the message is recorded; the page says "Cannot be removed here" with the explanation it has. For conversations the admin is not in nothing changes. `POST /api/admin/storage/remove` needs no change.
8. The download rule does not change.

**Tests, first and seen to fail:**
- Somebody with more than 100 unread messages opens the conversation: an older one with an "after seeing" lifetime, not on the page they were given, does not count as seen and does not go, until they scroll up to it.
- With two members connected live, a message read as it arrives and then given the lifetime goes the chosen time after it was set, with nobody loading the conversation again; the same in a thread.
- A live message held below what the reader is looking at is not seen until they reach it, in the channel and in a thread.
- A lifetime set long after everybody read the message does not remove it at once; replacing a lifetime does not lengthen the time.
- A member who has not seen it holds it, as today; a member who blocked the sender does not, as today.
- An existing view keeps its time; ids from another conversation or thread record nothing; a mark without ids records nothing.
- A page's views are stored when its answer arrives, and a page whose views cannot be stored is still answered.
- The storage list: no id before the admin has seen the message, an id after, for both kinds that go by reading.

**Commit:** plain sentences, for example "Count a message read as it arrives as seen, so it goes on time".

### Task 11: Specifications, guides and the desktop app

**Files:**
- Modify: `openspec/specs/messaging/{attachments,channels}/spec.md`, `openspec/specs/platform/operations/spec.md`, `openspec/specs/clients/web/spec.md`, `docs/using-baraza.md`, `docs/hosting.md`, `packages/ui/app/lib/guide-content.ts`

- [ ] **Step 1: Write the requirements** the proposal lists into the specifications, each with at least one scenario taken from the tests above. Include replies of deleted messages in the Threads requirement of messaging/channels. Leave the moderation requirement as it is: it is now met.
- [ ] **Step 2: Add the guides:** finding a file, freeing space and saving mobile data for everybody; storage and removing files for admins. Both languages where the guides have both.
- [ ] **Step 3: Check the desktop app** by hand: photos, download, delete and the panel in a built app against a local server, including "This device can't tell when it is on mobile data." on Linux.
- [ ] **Step 4: Run everything:** `openspec validate --specs`, both sets of checks, `bun run build`, and the whole Playwright suite. Expected: PASS.
- [ ] **Step 5: Commit** "Describe media and files in the guides and specifications".
