# Desktop Notices Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The desktop app notifies about every conversation, by the server's decision.

**Architecture:** `notify` gains a second way of reaching somebody beside push: a private frame to connections that asked for it. The handshake settles whether the app raises banners from those frames or, with an older server, from live messages.

**Tech Stack:** Go 1.27.5, coder/websocket, sqlc; Wails 3.2.0 desktop service.

**Spec:** [design.md](design.md)

## Global Constraints

- Branch `desktop-notices`. Never commit `openspec/config.yaml` or `.agents/`.
- Commit messages describe the software in plain sentences: no task numbers, no tool references, no `Co-Authored-By` or session trailers. Never `--no-verify`.
- Go uses the standard library `uuid` package, where `uuid.Nil()` is a function.
- Never raise a real notification: a stand-in notifier, and `DBUS_SESSION_BUS_ADDRESS=unix:path=/nonexistent`.
- Go tests need `BARAZA_TEST_DATABASE_URL` from `.env.example`; never print it. Run only the touched packages and, in `httpapi`, the touched tests, each with a time limit. The full set runs on GitHub.
- "room" and "server" are never shown to people.

## Review Focus

1. A new app with an older baraza, and an older app with a new one: one banner for a message, never two or none (Tasks 1 and 2).
2. A second node holds the desktop's connection: it is told, once (Task 1).
3. Somebody signs out or changes baraza as a frame arrives: nothing is shown for whoever left (Task 2).
4. A message is deleted before its banner is up, or edited while words are hidden: no old words are shown (Tasks 1 and 2).
5. A very long message, or one that is only files: the frame fits, and the banner says something (Task 1).

---

### Task 1: The server tells a person's desktop

**Files:**
- Modify: `server/internal/notify/notify.go`, `server/internal/realtime/{hub,private,socket}.go`, `server/internal/httpapi/{server,realtime}.go`, and where messages are edited and deleted in `server/internal/httpapi`
- Create: `server/internal/httpapi/notices.go`, `server/internal/httpapi/notices_api_test.go`; a query `ListNotifiedAbout :many` (user ids by event id) in `server/internal/db/queries/notifications.sql`
- Test: `server/internal/notify/notify_test.go`

**Interfaces:**
- Produces: `realtime.FrameNotice = "notice"`, `realtime.FrameNoticeChanged = "notice.changed"`; `Connection.Notices bool`; the query `notices=1` and the answer's header `Baraza-Notices: 1`.
- Produces: `notify.Telling` with `Tell(ctx context.Context, userID uuid.UUID, about Delivery, reason Reason)`, set by `(*Service).WithTelling(Telling) *Service`.
- `notice` payload: `{message, room, name, direct, hostedElsewhere, noReply, thread, senderName, body, reason}`. `notice.changed` payload: `{message, room, body?, gone}`.

- [x] **Step 1: Write failing tests in `notify_test.go`**, with a stand-in `Telling`: told for a direct message, a mention, level `all`, a reply in a followed thread; not told for level `none`, muted, a silencing status, a chosen summary, the sender; told within the push window when push is held back; told once for a message delivered twice; a watched channel's message not told; a reply in a watched channel's thread told and not pushed.
- [x] **Step 2: Run them and see them fail**: `go test ./internal/notify`
- [x] **Step 3: Implement.** Ask for the summary and the window apart (`heldBack` is both). Ask for watching and silencing apart (`suppressed` is both).
- [x] **Step 4: Write failing tests in `notices_api_test.go`** over real connections: with `notices=1` the header is there and the frame comes for a conversation not subscribed to; without it neither; a token without `channel.read` gets nothing; a message of 20,000 characters arrives with at most 1000 and an ellipsis; a message of files only names them; an edit and a deletion send `notice.changed` to those who hold a notification and to nobody else; a frame whispered from another node arrives once.
- [x] **Step 5: Implement.** `SendToUser` skips a connection without `Notices` for these two frames, and does not count it as found. Send from the background work that raises notifications, never in the request.
- [x] **Step 6: Run the touched tests with `-race`, `go vet`, `golangci-lint run`, then commit.**

### Task 2: The desktop raises its banners from them

**Files:**
- Modify: `apps/desktop/internal/api/live.go`, `whoami.go`
- Test: `apps/desktop/internal/api/live_test.go`
- Docs: `docs/using-baraza.md` and its copy in `apps/docs` where the guide says which conversations notify

**Interfaces:**
- Consumes: the query, header, frames and payloads of Task 1.

- [x] **Step 1: Write failing tests** against a stand-in server: with the header, a `notice` raises one banner and the live copy of the same message none; without it, the live copy raises one, by `UseChoices` as today; `notice.changed` with words changes the banner, with `gone` removes it, and one that comes first keeps a later `notice` for that message from showing; nothing for a conversation in front, except a reply in a thread, which is `Beside`; hidden words stay hidden after an edit; nothing after signing out or changing baraza; after a reconnection the header is read again.
- [x] **Step 2: Run them and see them fail**: `cd apps/desktop && DBUS_SESSION_BUS_ADDRESS=unix:path=/nonexistent go test ./internal/api`
- [x] **Step 3: Implement.** Read the header from the response of `websocket.Dial`, and keep it with the connection. The title is the sender's name in a direct conversation, and the sender's and the channel's otherwise, "Amina · general", as [design.md](design.md) has it. Keep `UseChoices` for older servers.
- [x] **Step 4: Update the guide**: every conversation, by the choices made for it; remove what it says of conversations opened since the start and of threads.
- [x] **Step 5: Run the desktop's Go tests with `-race`, `go vet`, the docs checks, then commit.**

### Task 3: A push carries what the conversation shows

- [x] Words as they stand when sent, and only to somebody who may read them then, by the same questions as a notice.

### Task 4: What was missed, and which conversation

**Files:**
- Modify: `server/internal/httpapi/realtime.go`, `notices.go`; a query in `server/internal/db/queries/notifications.sql`; `apps/desktop/internal/api/live.go`, `notices.go`; `apps/desktop/internal/notify` where a banner says how many
- Test: `server/internal/httpapi/notices_api_test.go`, `apps/desktop/internal/api/notices_test.go`
- Docs: `docs/integrating.md`, `docs/using-baraza.md`

- [x] **Step 1: The server, tests first:** the time in the handshake; `since` answered with one notice for each conversation, `missed` counted, the newest message and its present words; none for what was read, silenced, summarised, withdrawn, left or blocked; only to the connection that asked; the limits of 20 conversations and a week; a `since` that is no number is as if it were not there.
- [x] **Step 2: The desktop, tests first:** asks only on connecting again as the same person to the same baraza; the server's time and not its own; no second banner for a message already told of; one banner for a conversation, saying how many; hidden words stay hidden; an older server; the channel's name in the title and not in a direct conversation.
- [x] **Step 3: The guides, then the checks, then commit, server and desktop apart.**
