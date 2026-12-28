# Leaving and Deleting Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let people take a break from their account, or delete it with or without what they shared, after a wait an admin can set.

**Architecture:** Both choices set `users.away_since`; a deletion also sets `delete_after`. `identity.StartSession`, which every sign-in reaches, ends either. A background job marks a due account as being erased, which is the point of no return, then leaves its channels and erases it in one transaction. Everything that lists, notifies or counts people asks whether they are away.

**Tech Stack:** Go 1.27.5, Echo, sqlc, PostgreSQL; Nuxt 4, Vue 3, reka-ui, VueUse, date-fns, Vitest, Playwright.

**Spec:** [design.md](design.md)

## Global Constraints

- Work on branch `leaving-and-deleting`, cut from `media-and-files` once that work is finished. Never commit `openspec/config.yaml` or `.agents/`.
- Commit messages describe the software in plain sentences: no task numbers, no tool references, no `Co-Authored-By` or session trailers. Never `--no-verify`.
- Migrations take the next free number above the highest on the branch and on `dev`. Every `.up.sql` has a `.down.sql`.
- After changing a query: `cd server && sqlc generate`. After changing a handler's request or response: `go generate ./internal/httpapi`, and give each new route an entry in `internal/httpapi/documentation.go`.
- Go uses the standard library `uuid` package, where `uuid.Nil()` is a function.
- Interface text ships in `packages/ui/locales/en.json` and `sw.json` together, in plain words. A server is a "baraza" in both, a channel is "kijiwe" in Swahili, and "room" is never shown. Extra detail goes behind an ⓘ button or a "More details" collapsible, never in the visible line.
- The ⓘ and the collapsible open by tap and by keyboard, not only on hover. Use the components the media work added; if it added none, build them on reka-ui's Popover and Collapsible in `packages/ui/app/components/ui`.
- The wait is `accounts.deletion_wait_days`: 30 by default, whole days, 7 to 90. The date is fixed when a deletion is booked.
- A break or a deletion never lifts a suspension.
- Nothing is described as deleted that is not.
- Go tests need `BARAZA_TEST_DATABASE_URL`; its value is in `.env.example`. A full server run needs `-timeout 40m`.

**Checks that end every task:** `cd server && go vet ./... && golangci-lint run && go test -timeout 40m ./...` for server work; `bun run typecheck && bun run lint && bun run test && bun run --filter=@baraza/ui test` for interface work.

## Review Focus

1. Somebody signs in at the moment the job reaches their account: they either get in with everything intact, or are refused; never signed in to a half-erased account (Tasks 1 and 6).
2. Two deleted people wrote one after the other in a channel: their messages must not be joined under one heading as if one person wrote both (Task 7).
3. Somebody returns from a break with messages scheduled for last week: none may go out by itself (Task 2).
4. The server stops halfway through erasing somebody: the next run finishes it, and running it twice does no harm (Task 6).
5. Somebody who signs in only with a passkey or a provider has no password to type: they are told to sign in again first, in words about deleting rather than about usernames (Task 5).

---

### Task 1: The away state, and coming back

**Files:**
- Create: `server/internal/db/migrations/NNN_leaving.{up,down}.sql`, `server/internal/identity/away.go`, `server/internal/identity/away_test.go`
- Modify: `server/internal/db/queries/users.sql`, `identity/session.go`, `identity/service.go`, `apitokens/apitokens.go`, `httpapi/eventfeeds.go`, and the callers of `StartSession` in `httpapi` (`authroutes.go`, `passkeyroutes.go`, `oauthroutes.go`, `oauthfinish.go`, `secondfactorroutes.go`)

**Interfaces — produces:**

```sql
ALTER TABLE users
  ADD COLUMN away_since         TIMESTAMPTZ,
  ADD COLUMN delete_after       TIMESTAMPTZ,
  ADD COLUMN delete_content     BOOLEAN NOT NULL DEFAULT false,
  ADD COLUMN deletion_booked_by UUID REFERENCES users(id) ON DELETE SET NULL,
  ADD COLUMN deletion_reminded_at TIMESTAMPTZ,
  ADD COLUMN erasing_since      TIMESTAMPTZ,
  ADD CONSTRAINT users_deletion_is_away CHECK (delete_after IS NULL OR away_since IS NOT NULL);
ALTER TABLE sessions ADD COLUMN ended_away TEXT NOT NULL DEFAULT ''
  CHECK (ended_away IN ('', 'break', 'deletion'));
```

```go
// identity/away.go
func (s *Service) GoAway(ctx context.Context, userID uuid.UUID) error // also ends every session
func (s *Service) BookDeletion(ctx context.Context, userID, bookedBy uuid.UUID, after time.Time, content bool) error
func (s *Service) CancelDeletion(ctx context.Context, userID uuid.UUID) error // for an admin; leaves them away
func IsAway(user dbgen.User) bool
var ErrSuspended = errors.New("this account is suspended")

// httpapi: the one way a handler starts a session. Records the cancelled deletion in the audit log.
func (s *Server) startSession(c *echo.Context, user dbgen.User, address netip.Addr) (identity.Session, error)
```

- [ ] **Step 1: Write the failing tests** in `away_test.go` and the matching API tests:
  - `TestGoingAwayEndsEverySession`: two sessions, `GoAway`, both tokens give `ErrSessionInvalid`.
  - `TestSigningInEndsABreak`: `away_since` is NULL afterwards and the session's `ended_away` is `break`.
  - `TestSigningInCancelsADeletion`, once each for password, passkey, provider and second factor: `delete_after`, `delete_content`, `deletion_booked_by` and `deletion_reminded_at` are cleared, and `ended_away` is `deletion`.
  - `TestASuspendedPersonCancelsNothing`: suspended with a deletion booked, `StartSession` returns `ErrSuspended`, no session row exists, `delete_after` is unchanged.
  - `TestStartSessionRefusesAnAccountBeingErased`: with `erasing_since` set, `ErrAuthenticationFailed`.
  - `TestTokensAndFeedsPauseWhileAway`: an API token and a calendar feed are refused while away and work again after a sign-in.
- [ ] **Step 2: Run them.** `go test ./internal/identity ./internal/httpapi -run 'Away|Break|Deletion|Suspended|Erased'`. Expected: FAIL.
- [ ] **Step 3: Write the migration and queries.** Ending an absence is one `UPDATE ... WHERE id = $1 AND erasing_since IS NULL RETURNING`, so it waits for the job's lock and finds no row once erasing has begun.
- [ ] **Step 4: Implement `away.go`, then `StartSession`** in this order: load the user, refuse if suspended, end the absence, create the session. Each sign-in route answers `ErrSuspended` exactly as it answers a failed sign-in, so suspension is still not disclosed.
- [ ] **Step 5: Move every `StartSession` call in `httpapi` to `startSession`.** Guest sessions keep calling `identity` directly.
- [ ] **Step 6: Return `endedAway` from the current-session route**, so a client can welcome somebody back.
- [ ] **Step 7: Run the checks and commit.**

### Task 2: Quiet while away

**Files:**
- Modify: `server/internal/db/queries/` (`search.sql` `SearchPeople`; `rooms.sql` `ListRoomMembers`, `ListRoomMembersWithDisclosure`; `directory_profiles.sql`; `directory_search.sql`; `digests.sql` `ClaimDueNotificationDigests`, `ListDigestActivity`; `notifications.sql` `ListPushSubscriptions`; `scheduled.sql`; `integrations_webhooks.sql` `ClaimWebhookDeliveries`; `users.sql`), the automatic reply and call ringing code, and the direct chat response in `httpapi`
- Create: `server/internal/httpapi/away_api_test.go`

**Interfaces:**
- Consumes: `away_since` and the sign-in behaviour from Task 1.
- Produces: `otherInactive bool` on a direct chat between two people; `failed_reason = 'away'` on a scheduled message whose time passed during an absence.

- [ ] **Step 1: Write the failing tests:** `TestAnAwayPersonIsNotListed` (people search, directory, member list, mention suggestions), `TestAnAwayPersonIsNotDisturbed` (no push, digest, ring or automatic reply; the notification is still stored), `TestADirectChatSaysTheyAreNotActive` (the same answer for a break and for a booked deletion), `TestTheirWebhooks` (their own outgoing webhook waits; one that posts into a channel still works), `TestMessagesScheduledDuringABreakWait` (not sent while away; after signing in, still not sent, and listed with reason `away`; sending now or choosing a new time works).
- [ ] **Step 2: Run them.** Expected: FAIL.
- [ ] **Step 3: Implement.** Filter in SQL with `away_since IS NULL`. Lists that decide access or deliver messages are not filtered: find each caller of `ListRoomMembers` first, and add a separate query where a caller needs everybody.
- [ ] **Step 4: Scheduled messages.** `ClaimDueScheduledMessages` skips away senders. Ending an absence sets `failed_reason = 'away'` on their overdue messages in the same transaction. Listing, changing and sending now accept that reason; changing clears it.
- [ ] **Step 5: Run the checks and commit.**

### Task 3: Who counts as an admin

**Files:**
- Modify: `server/internal/db/queries/roles.sql` (`CountUsersWithPermission`, `CountUsersWithPermissionOutsideRole`), `projects_core.sql` (`CountProjectAdmins`), `directory_companies.sql` (`CountCompanyAdministrators`)
- Create: `server/internal/httpapi/leavingblocks.go`, `server/internal/httpapi/leaving_blocks_api_test.go`

**Interfaces — produces:**

```go
type leavingBlock struct {
	Kind string `json:"kind"` // "baraza", "project" or "company"
	Name string `json:"name"`
	Link string `json:"link"` // where to hand it over
}
type leavingAlone struct{ Kind, Name string } // projects and companies nobody else is in
func (s *Server) leavingBlocks(ctx context.Context, userID uuid.UUID) (blocks []leavingBlock, alone []leavingAlone, err error)
```

- [ ] **Step 1: Write the failing tests:** `TestAnAwayOrSuspendedAdminDoesNotCount` (for the baraza, a project and a company: removing the only active admin is refused), `TestASuspensionThatEndedCounts`, `TestTheOnlyAdminIsBlocked` (each kind is named), `TestWorkNobodyElseIsInDoesNotBlock` (returned in `alone`).
- [ ] **Step 2: Run them.** Expected: FAIL.
- [ ] **Step 3: Implement.** Suspended means what `isSuspended` means: no end date, or one still to come. Members from other barazas in a project count as other people.
- [ ] **Step 4: Run the checks and commit.**

### Task 4: Erase completely

**Files:**
- Modify: `server/internal/rooms/erasure.go`, `server/internal/db/queries/erasure.sql`, `server/internal/attachments/uploads.go` (`ReclaimQueuedPieces`), `file_uploads.sql`, `users.sql` (`UsernameHeldByOther`), `identity/username.go`, `rooms/verifiable_test.go`, `projects/erasure_test.go`
- Create: a migration for `held_usernames`, `server/internal/rooms/erasure_test.go`

**Interfaces — produces:**

```sql
CREATE TABLE held_usernames (username_folded TEXT PRIMARY KEY, free_at TIMESTAMPTZ NOT NULL);
```

```go
type EraseOptions struct {
	Content   bool          // also empty messages and delete files
	HoldNames time.Duration // settings.UsernameHoldDays
}
func (s *Service) Erase(ctx context.Context, userID uuid.UUID, options EraseOptions) (Erasure, error) // one transaction
```

`Erasure` gains `FilesRemoved`, `ProjectsRemoved` and `CompaniesRemoved`.

- [ ] **Step 1: Write the search that proves it.** `TestNothingNamesAnErasedPerson` gives one person a distinctive username, former username, display name, email and IP address, and has them do everything the design's list names. After erasing, it searches every text, `inet`, `jsonb` and `bytea` column of every table, read from `information_schema`, for each value. A short list of exceptions in the test names each table the design says keeps a name, with the reason. Run it for both choices.
- [ ] **Step 2: Write the other failing tests:** `TestKeepingLeavesEveryMessageReadable`, `TestDeletingTooEmptiesMessagesAndRemovesFiles`, `TestAFileSomebodyElseAlsoUploadedSurvives`, `TestAFailedRemovalFromStorageIsRetried`, `TestAnErasedNameIsHeldThenFree` (registering and renaming are both refused, then allowed), `TestANewOwnerOfTheNameWroteNothing`, `TestWorkNobodyElseIsInGoes`, `TestSharedWorkStaysWithoutTheirName`, `TestAFailurePartWayErasesNothing`. Extend the project replay test to both choices.
- [ ] **Step 3: Run them.** Expected: FAIL. The first test's output is the list of what to clear.
- [ ] **Step 4: Implement `Erase`** in one transaction: names and addresses first, then content when asked, then files into `storage_deletions`, then held names, then the account. Files never sent go in both cases. Names inside `audit_entries.detail` are replaced only where a value equals one of theirs exactly.
- [ ] **Step 5: Make the queue safe for shared files.** `ReclaimQueuedPieces` removes a key from storage only when no attachment uses it as its file or its preview, and otherwise only drops it from the queue.
- [ ] **Step 6: Reserve `erased`** in `identity/username.go`.
- [ ] **Step 7: Run the checks and commit.**

### Task 5: Asking to leave

**Files:**
- Create: `server/internal/httpapi/leavingroutes.go`, `leaving_api_test.go`, `leavingmail.go`
- Modify: `settings/accounts.go`, `nameroutes.go` (`confirmIdentity`), `routes.go`, `documentation.go`, `audit/audit.go`, `packages/types/src`, the shared API client

**Interfaces:**
- Consumes: `GoAway`, `BookDeletion` (Task 1); `leavingBlocks` (Task 3).
- Produces:

```
GET  /api/account/leaving   -> { waitDays, blocks, alone, hasPassword, recentSignInUntil }
POST /api/account/break     { password } -> 204
POST /api/account/deletion  { password, deleteContent: boolean } -> { deleteAfter }
409 with { blocks } when they are the only admin
```

`DeletionWaitDays Key = "accounts.deletion_wait_days"`, and audit actions `user.away`, `user.deletion.booked`, `user.deletion.cancelled` and `user.deleted`.

- [ ] **Step 1: Write the failing tests:** `TestTakingABreak`, `TestBookingADeletion` (the date is the wait from now, and changing the setting afterwards does not move it), `TestTheWaitIsSevenToNinetyDays` (6, 91 and 7.5 are refused), `TestLeavingNeedsProof` (wrong password, no recent sign-in, API token, guest, and an app's account are each refused), `TestLeavingAttemptsAreLimited`, `TestTheChoiceMustBeMade` (a missing `deleteContent` is refused, never assumed), `TestBookingIsEmailed` (only to a confirmed address, only when mail is set up, and a mail failure does not stop the booking).
- [ ] **Step 2: Run them.** Expected: FAIL.
- [ ] **Step 3: Give `confirmIdentity` the action it is for**, so the message for somebody without a password reads "Sign out and in again, then come back here within 15 minutes." Changing a username keeps its own wording.
- [ ] **Step 4: Implement the setting, routes and email.** The email says what will happen, on what date, how to cancel, and what to do if it was not them.
- [ ] **Step 5: Run the checks and commit.**

### Task 6: Finishing a deletion

**Files:**
- Create: `server/internal/httpapi/deletions.go`, `deletions_test.go`
- Modify: `httpapi/oauthfinish.go` (`sweepCeremoniesPeriodically` runs it), `users.sql`, `leavingmail.go`

**Interfaces:**
- Consumes: `Erase` (Task 4), `leavingBlocks` (Task 3), `rooms.Service.Leave`.
- Produces: `func (s *Server) FinishDeletions(ctx context.Context) (int, error)`, `func (s *Server) RemindOfDeletions(ctx context.Context) (int, error)`

- [ ] **Step 1: Write the failing tests:** `TestADueDeletionHappens` (both choices), `TestOneNotYetDueDoesNot`, `TestSigningInAsItIsDue` (run together many times: always wholly in or wholly refused), `TestStoppedPartWayIsFinished` (with `erasing_since` set and some channels left), `TestTwoServersEraseOnce`, `TestTheLastAdminIsLeftAlone` (nothing changes, it is logged, and it is tried again a day later), `TestASuspendedPersonsDeletionStillHappens`, `TestTheReminderIsSentOnce` (3 days before).
- [ ] **Step 2: Run them.** Expected: FAIL.
- [ ] **Step 3: Implement in four steps,** each safe to repeat:
  1. In a short transaction, lock one due account with `FOR UPDATE SKIP LOCKED`, check it is still booked and not blocked, and set `erasing_since`. An account whose `erasing_since` is over an hour old is taken up again.
  2. Leave each channel with `Leave`, so other barazas hear of it. Direct chats are not left.
  3. Call `Erase`. The lock from step 1 must be released before this and before step 2: an event refers to its sender, and would wait for it.
  4. Record `user.deleted` with the counts and no name.
- [ ] **Step 4: Run the checks, and `go test -race -run Deletion ./internal/httpapi`. Commit.**

### Task 7: The screens

**Files:**
- Create: `packages/ui/app/components/LeavingAccount.vue`, `DeleteAccountDialog.vue`, `packages/ui/app/composables/useLeaving.ts`, and their tests
- Modify: `packages/ui/app/pages/settings.vue`, the function `nameAt` and the timeline's grouping in `packages/ui/app/lib`, `ChatRoom.vue`, `ScheduledList.vue`, both locale files

**Interfaces — consumes:** the routes in Task 5, `endedAway` (Task 1), `otherInactive` and the `away` reason (Task 2).

- [ ] **Step 1: Write the failing tests:** neither choice is selected at first and the button stays off until one is; the button carries the date; "What can't be deleted" is closed at first and lists the design's five points; projects and companies that will go too are named outside the collapsible; a block names each thing to hand over, with its link; somebody without a password is asked to sign in again; `erased@` anything reads "Deleted account" and does not open a profile; two neighbouring messages from deleted accounts are not grouped.
- [ ] **Step 2: Run them.** `bun run --filter=@baraza/ui test`. Expected: FAIL.
- [ ] **Step 3: Implement**, with the design's wording. Dates use date-fns in the reader's language. After booking, the signed-out page says "Your account will be deleted on 23 January. Sign in before then to keep it."
- [ ] **Step 4: Welcome back.** One line when `endedAway` is set, shown once for each session, and announced to screen readers. The desktop app shows it too.
- [ ] **Step 5: Run the accessibility suite** on the section, the open dialog, and the dialog showing a block. Run the checks and commit.

### Task 8: For admins

**Files:**
- Modify: `server/internal/httpapi/peopleroutes.go`, `moderationroutes.go`, `routes.go`, `documentation.go`, `packages/ui/app/pages/people.vue`, the admin settings page, both locale files
- Create: `server/internal/httpapi/admin_deletion_api_test.go`

**Interfaces — produces:**

```
POST   /api/admin/users/:id/deletion { reason, deleteContent } -> { deleteAfter }
DELETE /api/admin/users/:id/deletion -> 204
people list: away: "" | "break" | "deletion", deleteAfter, deletionBookedByAdmin
```

- [ ] **Step 1: Write the failing tests:** `TestAnAdminBooksADeletion` (same wait, same email, and the person can cancel it), `TestItNeedsAdministrationAndAReason`, `TestAnAdminCannotDeleteAnAdmin`, `TestAnAdminCancelsOnlyWhatAnAdminBooked`, `TestEachIsInTheActivityLog`.
- [ ] **Step 2: Run them.** Expected: FAIL.
- [ ] **Step 3: Implement the routes**, then the person's state and the two actions on the people page, and the wait among the admin settings with an ⓘ saying that dates already given do not change.
- [ ] **Step 4: Run the checks and commit.**

### Task 9: Guides, specifications and the whole path

**Files:**
- Modify: `docs/privacy-policy.md`, `docs/terms-of-use.md`, `docs/using-baraza.md`, `docs/hosting.md`, `docs/moving-from-telegram-and-whatsapp.md` where they describe leaving, `openspec/specs/identity/authentication/spec.md`, `openspec/specs/platform/operations/spec.md`, `CHANGELOG.md`, and the help pages in the app
- Create: a Playwright test beside the existing ones

- [ ] **Step 1: Rewrite the privacy policy's sections on erasing and deleting.** Remove "There is no button a member can press." List what stays, matching the design's table and the exceptions in `TestNothingNamesAnErasedPerson`. Say that restoring an old backup brings deleted accounts back, and what an operator should do then.
- [ ] **Step 2: Update the guides and the specifications**, with a scenario for each rule in the design.
- [ ] **Step 3: Write the browser test:** book a deletion, see the date, sign in, see the welcome; then take a break and come back.
- [ ] **Step 4: Check both in the desktop app**: booking signs it out cleanly, and signing in again shows the welcome.
- [ ] **Step 5: Run every check and commit.**

## Added after the codes for channels (2026-12-28)

- [ ] When an account is closed for good or erased, the invitations of its that are stopped at that moment are cancelled, before anything else is deleted and in the same transaction, judged by the same function that stops them. The others go on working.
- [ ] `invitations.created_by_address` is cleared as the sender of their messages is.
