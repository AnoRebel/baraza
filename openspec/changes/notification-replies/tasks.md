# Notification Replies Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Reply to a message, mark it as read, or decline a call from its notification, on desktop and web.

**Architecture:** Two new server routes act on a message by its identifier and decide where a reply belongs. The desktop app's Go side and the web's service worker each show the actions and call those routes with no window open. Words that could not be sent become the conversation's draft.

**Tech Stack:** Go 1.27.5, Echo, Wails 3.2.0 notifications service, godbus 5; Nuxt 4, Workbox service worker, Vitest, Playwright.

**Spec:** [design.md](design.md)

## Global Constraints

- Work on branch `notification-replies`, cut from `media-and-files` once that work is finished. Never commit `openspec/config.yaml` or `.agents/`.
- Commit messages describe the software in plain sentences: no task numbers, no tool references, no `Co-Authored-By` or session trailers. Never `--no-verify`.
- After changing a handler's request or response: `go generate ./internal/httpapi`, and give each new route an entry in `internal/httpapi/documentation.go`.
- Go uses the standard library `uuid` package, where `uuid.Nil()` is a function.
- Interface text ships in `packages/ui/locales/en.json` and `sw.json` together, with the design's words. A server is a "baraza" in both, and "room" is never shown.
- Notification code is tested without a real notification service: an interface in Go, a private D-Bus session on Linux, and exported functions for the worker. Never raise test notifications on the desktop of whoever runs the tests.
- Go tests need `BARAZA_TEST_DATABASE_URL`; its value is in `.env.example`. A full server run needs `-timeout 40m`.

**Checks that end every task:** `cd server && go vet ./... && golangci-lint run && go test -timeout 40m ./...` for server work; `cd apps/desktop && go vet ./... && go test ./...` for desktop work; `bun run typecheck && bun run lint && bun run test && bun run --filter=@baraza/ui test` for interface work.

## Review Focus

1. The connection drops after the server took the reply but before it answered: the message appears once, and the person is not told it failed (Tasks 1 and 2).
2. The message was deleted, or the person left or was silenced, between the notification and the reply: refused, and the words are kept (Tasks 1, 2 and 4).
3. Two notifications from two barazas are showing on the desktop: each reply goes to its own (Task 2).
4. Somebody already has a half-written message in that conversation when a reply fails: both survive (Tasks 2 and 4).
5. Somebody signs out, or another person signs in, with notifications still showing: a reply is never sent as the wrong person (Tasks 2 and 4).

---

### Task 1: Answer a message, and mark it seen

**Files:**
- Create: `server/internal/httpapi/answerroutes.go`, `answer_api_test.go`
- Modify: `server/internal/httpapi/routes.go`, `documentation.go`, `server/internal/push/{push,payload,notify}.go` and their tests, `server/internal/notify` (`Delivery` gains the thread root)

**Interfaces, produces:**

```
POST /api/rooms/:id/messages/:eventId/answer   {body, clientToken} -> the message, as sending gives it
POST /api/rooms/:id/messages/:eventId/seen     -> 204
```

```go
// push.Payload gains:
Thread string `json:"thread,omitempty"` // the thread's root, if the message is in one
Reply  bool   `json:"reply,omitempty"`  // whether Reply and Mark as read may be offered
```

- [ ] **Step 1: Write the failing tests:** `TestAnAnswerGoesWhereTheMessageWas` (channel, direct chat, and a thread's reply lands in the thread); `TestAnAnswerMarksItRead`, thread and channel each, and never moves the mark backwards; `TestAnAnswerTwiceIsPostedOnce` with one token; `TestAnAnswerIsRefusedAsSendingIs` for a non-member, a banned and a silenced person, and a message that is deleted, expired, from a blocked person, or in another conversation; `TestAnAnswerReachesTheHostingBaraza` for a conversation hosted elsewhere; `TestSeenMarksReadUpToThatMessage`; `TestAPushOffersAReplyOnlyWithItsWords`: `reply` and `thread` are set with content shown, and absent with it hidden, for calls and for events.
- [ ] **Step 2: Run them.** `go test ./internal/httpapi ./internal/push -run 'Answer|Seen|OffersAReply'`. Expected: FAIL.
- [ ] **Step 3: Implement.** `answer` carries `s.requirePosting()`, finds the message as the reader may see it, then calls `postMessage` with its thread root, or the code behind `handleSendToRemoteRoom` when the conversation has a home elsewhere. It marks read after sending; a failure to mark read is logged and does not fail the answer.
- [ ] **Step 4: Run the server checks.** Expected: PASS.
- [ ] **Step 5: Commit** "Answer a message by naming it".

### Task 2: Actions on the desktop app's notifications

**Files:**
- Create: `apps/desktop/internal/notify/actions.go`, `apps/desktop/internal/api/answer.go`, tests beside each
- Modify: `apps/desktop/internal/notify/notify.go`, `apps/desktop/internal/api/{live,words,service}.go`, `apps/desktop/main.go`, `apps/desktop/internal/shell/menu.go` and its generated names, `apps/desktop/frontend/app/plugins/identity.client.ts` and the plugin that handles `notification:open`, `packages/ui/app/composables/useDraft.ts`, both locales

**Interfaces, produces:**

```go
// notify
type Kind string // "message", "call", "plain"
type Action struct { Kind string; Text string; Target Target } // Kind: "open", "reply", "read", "decline"
// Target gains Thread. Platform gains SendNotificationWithActions and RegisterNotificationCategory.
func (n *Notifier) Show(title, body string, kind Kind, target Target) error
func (n *Notifier) OnAction(do func(Action)) // replaces OnOpen
func (n *Notifier) UseWords(words Words)     // registers the categories again
// api
func (s *Service) Answer(ctx context.Context, target Target, text string) error // to target.Server, whichever is current
func (s *Service) Seen(ctx context.Context, target Target) error
func (s *Service) Decline(ctx context.Context, target Target) error
```

```ts
// useDrafts gains; joins with a new line when something is already there
add(key: string, text: string): void
```

- [ ] **Step 1: Write the failing tests** with the fake `Platform`: a message offers Reply and Mark as read, a call Decline, a reminder neither, and a message with its content hidden neither; each response becomes the right `Action`, with the typed text; an empty reply is an open. With a test server: `Answer` goes to the notification's baraza when another is current; retries once with the same token after a dropped connection, and not after a refusal; does not send when that baraza was signed out of, or signed in as somebody else since. And `useDrafts().add` with and without existing text.
- [ ] **Step 2: Run them.** Expected: FAIL.
- [ ] **Step 3: Implement.** `Target` records who was signed in when the notification was shown. A failed answer shows "Your reply wasn't sent" as a plain notification whose target carries the text; opening it emits `notification:open` with `text`, and the interface calls `add` with the composer's key (`roomId`, or `roomId/thread/rootId`) before going there. A failed Mark as read or Decline is logged only.
- [ ] **Step 4: Run the desktop and interface checks,** and `GOOS=windows go vet ./...`. Expected: PASS.
- [ ] **Step 5: Commit** "Reply to a message from its notification on the desktop".

### Task 3: Typed replies on Linux

**Files:**
- Create: `apps/desktop/internal/notify/platform_linux.go`, `platform_linux_test.go`, `platform_other.go`
- Modify: `apps/desktop/main.go`, `apps/desktop/go.mod` (godbus becomes direct)

**Interfaces, produces:** `func NewPlatform() Platform`: our own on Linux, Wails' service elsewhere. It takes over what Wails' did there: replacing a notification by its ID, removing one, and opening on a click.

- [ ] **Step 1: Write the failing tests** against a small stand-in notification service on a private bus (`dbus-run-session`, skipped with a reason where it is missing): with `inline-reply` offered, Reply is an action of that name with the placeholder hint, and `NotificationReplied` gives the text; without it, Reply is a button that opens; without `actions`, nothing extra is sent; a second message replaces the first; a signal for somebody else's notification is ignored; the service restarting does not lose later notifications; no bus at all is quiet.
- [ ] **Step 2: Run them.** Expected: FAIL.
- [ ] **Step 3: Implement.** Ask `GetCapabilities` again when the service's owner changes. Escape the body where `body-markup` is offered, so a message cannot add links or formatting.
- [ ] **Step 4: Run the desktop checks.** Expected: PASS.
- [ ] **Step 5: Commit** "Type a reply in the notification on Linux".

### Task 4: Actions on the web's notifications

**Files:**
- Create: `apps/web/app/service-worker/actions.ts`, `actions.test.ts`, `packages/ui/app/lib/notificationStore.ts`, `notificationStore.test.ts`, `apps/web/app/plugins/notification-actions.client.ts`
- Modify: `apps/web/app/service-worker/sw.ts`, `ChatRoom.vue`, `ThreadPanel.vue`, `apps/web/tests/milestone-8.spec.ts`, both locales

**Interfaces, produces:**

```ts
// actions.ts, with no worker globals, so it can be tested
export function actionsFor(payload: PushPayload, words: Words): NotificationActionInit[];
export async function act(input: { action: string; reply?: string; data: NotificationData },
  using: { fetch: typeof fetch; store: NotificationStore }): Promise<{ open?: string; failed?: string }>;
// notificationStore.ts, in the Cache API, which the page and the worker both reach
{ words(): Promise<Words>; keepWords(words: Words): Promise<void>;
  keepUnsent(key: string, text: string): Promise<void>; takeUnsent(key: string): Promise<string | null>;
  forget(): Promise<void> }
```

- [ ] **Step 1: Write the failing tests:** the actions for a message, a hidden message, a call and an event; a typed reply posts to `answer` with a token and is retried once with the same one after a network failure; Reply with no text opens the conversation with the message box focused; a refusal, or being signed out, keeps the words and shows the failure notification; `takeUnsent` returns the words once; signing out forgets them; words fall back to English before the page has given any.
- [ ] **Step 2: Run them.** Expected: FAIL.
- [ ] **Step 3: Implement.** Reply is `{ action: "reply", type: "text", title, placeholder }`. The page gives the worker its words at start and on a change of language. A conversation takes its unsent words on opening, and when a window already showing it is brought forward, and adds them to its draft. The notification's data records who it was for, and `act` refuses when `/api/me` is somebody else.
- [ ] **Step 4: Extend the browser test:** the served worker handles `event.action`; words put in the store appear in the message box, after an existing draft, in a channel and in a thread.
- [ ] **Step 5: Run** the interface checks and `bunx playwright test milestone-8 messaging`. Expected: PASS.
- [ ] **Step 6: Commit** "Reply to a message from its notification on the web".

### Task 5: Tell people about it

**Files:** Modify `docs/using-baraza.md` (Notifications), `docs/privacy-policy.md` (Notifications), `docs/integrating.md` (the two routes)

- [ ] **Step 1: Write** what each system offers, in plain words; that hiding message text also hides the reply box; that anybody holding an unlocked device can reply; and what happens when a reply is not sent.
- [ ] **Step 2: List for Ano what can only be checked by hand,** and check what this machine allows, asking before showing anything on their desktop: a typed reply on Linux, on Windows and macOS builds, and in Chrome on Windows and Android.
- [ ] **Step 3: Run** `bunx prettier --check docs` and the docs build. Expected: PASS.
- [ ] **Step 4: Commit** "Explain replying from notifications".
