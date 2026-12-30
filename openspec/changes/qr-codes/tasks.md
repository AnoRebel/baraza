# QR Codes Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Invitations that work, and QR codes to join a channel, reach a person or get onto a baraza.

**Architecture:** Every code is an ordinary link to a page of the web app, so any phone's camera can open it. One component draws a link as a code. One function works out what a scanned link is, and one dialog offers a single button for it. The server gains two small lookups and no new kinds of secret.

**Tech Stack:** Go 1.27.5, Echo; Nuxt 4, Vue 3, reka-ui, VueUse, TanStack Form with Valibot, `uqr`, `barcode-detector` (its ponyfill, ZXing in WebAssembly), Vitest, Playwright.

**Spec:** [design.md](design.md)

## Global Constraints

- Tasks 1 and 2 are the repairs: branch `invitation-repairs`, cut from `media-and-files` once that work is finished, and built before the notification replies. Tasks 3 to 7: branch `chats-replies-codes`, after the notification replies. Never commit `openspec/config.yaml` or `.agents/`.
- Commit messages describe the software in plain sentences: no task numbers, no tool references, no `Co-Authored-By` or session trailers. Never `--no-verify`.
- After changing a handler's request or response: `go generate ./internal/httpapi`, and give each new route an entry in `internal/httpapi/documentation.go`.
- Interface text ships in `packages/ui/locales/en.json` and `sw.json` together, with the design's words. A server is a "baraza" in both, a channel is "kijiwe" in Swahili, and "room" is never shown.
- Nothing is fetched from another company's server: the reader's `.wasm` file is served by Baraza, on the web and in the desktop app. The reader is loaded only when the scanner opens.
- A scan never joins, sends or opens anything by itself. An invitation's secret is never logged, and never sent anywhere but the baraza it belongs to.
- Every refusal of an invitation reads the same: "This invitation can't be used. Ask for a new one."
- Controls work by keyboard, have spoken names, and are at least 44 px for touch.
- Tests use pretend cameras only. Ask Ano before turning on the real one.
- Go tests need `BARAZA_TEST_DATABASE_URL`; its value is in `.env.example`. A full server run needs `-timeout 40m`.

**Checks that end every task:** `cd server && go vet ./... && golangci-lint run && go test -timeout 40m ./...` for server work; `bun run typecheck && bun run lint && bun run test && bun run --filter=@baraza/ui test` for interface work.

## Review Focus

1. Somebody signs up from a single-use invitation to a private channel: they end up in the channel, though signing up already used it (Task 1).
2. Somebody opens an invitation signed out, signs in with a passkey, a provider or a second step, and still comes back to it (Task 1).
3. A code holds something hostile: a `javascript:` address, a look-alike host, a very long text (Task 5).
4. The camera is refused, missing, or in use by another app: the picture and link choices still work, and the light goes off on closing (Task 5).
5. A printed code whose username has changed since, or whose channel is gone: a plain answer, not an error (Tasks 3 and 4).

---

### Task 1: Invitations that open and work

**Files:**
- Create: `packages/ui/app/pages/invite/[secret].vue`, `packages/ui/app/composables/useInvitations.ts`, tests beside them, `apps/web/tests/invitations.spec.ts`
- Modify: `server/internal/httpapi/{invitationroutes,routes,documentation}.go`, `server/internal/invitations/invitations.go` and their tests, `packages/ui/app/pages/register.vue`, `packages/ui/app/composables/useAuth.ts`, `docs/using-baraza.md`, both locales

**Interfaces, produces:**

```
POST /api/invitations/look   {token | code} -> {kind: "channel" | "server", from, room?: {id, name, private}, member}
```

```ts
useInvitations(): { look(secret: string): Promise<InvitationView>; redeem(secret: string): Promise<InvitationView> }
// register() gains invitation?: string
```

- [x] **Step 1: Write the failing server tests:** `TestLookingSaysWhatAnInvitationIsFor`, channel and baraza; `TestLookingDoesNotUseItUp`; `TestLookingRefusesAsRedeemingDoes`: expired, revoked, used up, bound to another email and invented all give the same 404, and share redeeming's limits; `TestSigningUpWithAChannelInvitationLeadsIn`: a single-use one, claimed by signing up, then redeemed by the same person, makes them a member; `TestAReturningPersonIsNotLetBackIn`: somebody removed from the channel cannot use an invitation they already used to return.
- [x] **Step 2: Run them.** `go test ./internal/httpapi ./internal/invitations -run 'Look|SigningUp|Returning'`. Expected: FAIL.
- [x] **Step 3: Implement.** Registering adds the new account to the invitation's channel in the same step that claims it; redeeming twice stays harmless and adds nobody.
- [x] **Step 4: Write the failing browser tests:** a new person follows a link, signs up and lands in the channel; a member signs in and comes back to the link; somebody already in goes straight to the channel; the short code works on the sign-up page when the policy is `invitation`; a dead link shows the one refusal; the page's title and preview name only the baraza.
- [x] **Step 5: Implement the page and the sign-up field.** The field shows when the policy needs it or a link brought one. It accepts a whole link or a code.
- [x] **Step 6: Run** both sets of checks and `bunx playwright test invitations`. Expected: PASS.
- [x] **Step 7: Commit** "Open invitation links, and accept an invitation when signing up".

### Task 2: Draw a code, first on the two-step screen

**Files:**
- Create: `packages/ui/app/components/ui/qr/QrCode.vue`, `index.ts`, `QrCode.test.ts`
- Modify: `packages/ui/package.json` (`uqr`), `SecondFactorManager.vue`, both locales

**Interfaces, produces:** `<QrCode :value="string" :label="string" />`, a square SVG image with a spoken name.

- [x] **Step 1: Write the failing tests:** black on white whatever the theme; a clear edge of 4 squares; the label is its spoken name; a value too long to draw shows nothing but keeps the text beside it; and the two-step screen draws `setup.url` with the key still below it.
- [x] **Step 2: Run them.** Expected: FAIL.
- [x] **Step 3: Implement** with `encode` from `uqr`, `ecc: "M"`, `border: 4`, drawn in the template rather than as raw HTML.
- [x] **Step 4: Run** the interface checks. Expected: PASS.
- [x] **Step 5: Commit** "Show the code to scan when setting up two-step sign-in".

### Task 3: My code, and a person's page

**Files:**
- Create: `server/internal/httpapi/personroute.go` and its test, `packages/ui/app/pages/u/[username].vue`, `packages/ui/app/components/ShareCode.vue`, tests beside them
- Modify: `routes.go`, `documentation.go`, the account menu, both locales

**Interfaces, produces:**

```
GET /api/people/:username -> PersonHit, or 404
```

```ts
// ShareCode: a dialog with the name, the code, Copy link, Save picture, and Share where navigator.share exists
props: { open: boolean; title: string; hint?: string; url: string; fileName: string }
```

- [ ] **Step 1: Write the failing tests:** the route finds exactly whom people search would find for this reader, answers a changed username with the person's current one while the old name is held, and gives one 404 otherwise; the page's **Message** opens the conversation, and shows the usual refusal when the person cannot be messaged; signed out, it shows the baraza's name and **Sign in**, the same for a name that does not exist; your own page offers your code instead of **Message**; Save picture gives a PNG with the name under the code.
- [ ] **Step 2: Run them.** Expected: FAIL. **Step 3: Implement.** The link is `<canonical address>/u/<username>`, from the server's configured address.
- [ ] **Step 4: Run** both sets of checks. Expected: PASS.
- [ ] **Step 5: Commit** "Give everybody a code that leads to them".

### Task 4: Codes for channels and the baraza

**Files:**
- Create: `packages/ui/app/components/ChannelInvitations.vue`, its test
- Modify: `ChatRoom.vue` (wiring only), `people.vue`, `useInvitations.ts`, `apps/web/tests/invitations.spec.ts`, both locales

**Interfaces, consumes:** `ShareCode`, `useInvitations`. **Produces:** `useInvitations().issue(roomId, {expiresInHours, maxUses?})`, `.list(roomId)`, `.revoke(id)`.

- [ ] **Step 1: Write the failing tests:** any member of a public channel sees its code, which is its own page's link and makes no invitation; in a private channel only somebody with `channel.invite` sees **Invite with a code**, and only while the baraza offers invitations; 7 days is chosen, with 1, 30 and no end, and the dialog says the date; the list shows who made each, how often it was used and **Cancel**, and a cancelled one stops working at once; direct conversations, event conversations and channels hosted elsewhere offer none; a new baraza invitation on the People page shows its code.
- [ ] **Step 2: Run them.** Expected: FAIL. **Step 3: Implement.**
- [ ] **Step 4: Run** the interface checks and `bunx playwright test invitations accessibility`. Expected: PASS.
- [ ] **Step 5: Commit** "Invite people to a channel with a code".

### Task 5: Scan a code

**Files:**
- Create: `packages/ui/app/lib/scanned.ts`, `packages/ui/app/composables/useCodeReader.ts`, `packages/ui/app/components/ScanDialog.vue`, tests beside them, `apps/web/tests/scanning.spec.ts`
- Modify: `packages/ui/package.json` (`barcode-detector`), the build of both apps so they serve the `.wasm` file, the sidebar beside **New message**, `useCommands.ts`, the desktop's server list, both locales

**Interfaces, produces:**

```ts
export type Scanned =
  | { kind: "person"; host: string; username: string }
  | { kind: "channel"; host: string; roomId: string }
  | { kind: "invitation"; host: string; secret: string }
  | { kind: "baraza"; host: string; url: string }
  | { kind: "other"; text: string };
export function readScanned(text: string): Scanned; // https only, or http on localhost
useCodeReader(): { fromVideo(el: HTMLVideoElement): Promise<string>; fromPicture(file: Blob): Promise<string | null> }
```

- [ ] **Step 1: Write the failing tests** of `readScanned`: each kind; user details in the address, another scheme, a look-alike with extra path, and 10,000 characters are all "other". A bare address is a baraza only after its `/api/server` answers as one.
- [ ] **Step 2: Write the failing browser tests** with Chromium's pretend camera and a picture of a code: each kind shows its one button, and does nothing before it is pressed; another baraza's person, channel and invitation say what the design says; a refused or missing camera leaves the other two choices; every camera track is stopped after a read, on closing and on leaving the page; no request leaves the baraza's own address while reading.
- [ ] **Step 3: Run them.** Expected: FAIL. **Step 4: Implement.** Hide the camera where `mediaDevices` is missing, and fall back to the other two if no picture arrives within 5 seconds.
- [ ] **Step 5: Try the desktop app** off-screen with `BARAZA_MOCK_MEDIA`, and find out why the pretend camera's picture did not appear in the earlier check. Then ask Ano for one try with the real camera.
- [ ] **Step 6: Run** the interface checks and `bunx playwright test scanning accessibility keyboard`. Expected: PASS.
- [ ] **Step 7: Commit** "Scan a code to join, message or add a baraza".

### Task 6: Let a room full of people in

At a meeting everybody shares one internet address, and today five of them an hour can sign up. Decided by Ano on 2026-12-28: signing up with an invitation that works does not count towards that limit; the invitation's own limits decide.

**Files:** Modify `server/internal/httpapi/authroutes.go`, `invitationroutes.go`, `cache` limiter if it cannot yet ask without counting, their tests, `docs/hosting.md`

- [ ] **Step 1: Write the failing tests:** 40 people sign up from one address with one working link, and with one working code; a sign-up without an invitation, or with a wrong, used-up, expired or cancelled one, still stops at five; wrong codes stop at five and lock out as today, whatever working ones were tried between them; opening a working invitation does not use up the allowance for guesses; one address cannot make more than 200 accounts an hour even with an invitation; the invitation's own number of uses holds when 20 sign up at once.
- [ ] **Step 2: Run them.** Expected: FAIL. **Step 3: Implement.** Only failures count towards the limits on guessing. Refusals read the same as before, so the limit says nothing about which codes exist.
- [ ] **Step 4: Run** the invitation and registration tests. Expected: PASS.
- [ ] **Step 5: Commit** "Let everybody with an invitation sign up from one address".

### Task 7: Tell people about it

**Files:** Modify `docs/using-baraza.md` (Invitations, Direct messages, two-step sign-in), `docs/integrating.md` (the two routes), `docs/privacy-policy.md` (the camera)

- [ ] **Step 1: Write** how to show and scan each code, who can use one and for how long, that pictures are read on the device, and what is not possible between barazas.
- [ ] **Step 2: Run** `bunx prettier --check docs` and the docs build. Expected: PASS.
- [ ] **Step 3: Commit** "Explain codes and scanning".
