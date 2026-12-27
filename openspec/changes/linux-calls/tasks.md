# Calls on Linux Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The Linux desktop app never offers a call that does not work, and calls work there if they can.

**Architecture:** The app's Go side already tells the window what a machine lacks for calls. It says "not yet" for every Linux machine until calls are proven there. The second part changes how a call's sound and video are attached.

**Tech Stack:** Go 1.27.5, Wails 3.2.0, WebKitGTK, Vue 3, WebRTC, Playwright.

## What is known (2026-12-25)

Tested with Baraza's web app in a bare WebKitGTK 2.54.5 window with the desktop app's call settings, against Chromium, both with pretend cameras. The desktop app itself, other distributions and a real camera were not tested.

- The call connects, whoever starts it, and the other person's picture arrives. It freezes after 5 to 10 seconds. The machine was very busy, which may matter.
- The Linux side sends nothing. `useCall.ts` makes empty slots with `addTransceiver(kind)` and fills them with `replaceTrack`; in WebKitGTK such a slot never sends, whether filled before or after negotiating. `addTransceiver(track)` does send.
- Negotiating again after filling the slots fails with "Caps negotiation on pad sink_2 failed against codec preferences".

## Global Constraints

- Task 1: branch `invitation-repairs`, with the other repairs. Task 2: branch `linux-calls`, cut from `notification-replies` once that is finished. Never commit `openspec/config.yaml` or `.agents/`.
- Commit messages describe the software in plain sentences: no task numbers, no tool references, no `Co-Authored-By` or session trailers. Never `--no-verify`.
- Interface text ships in `packages/ui/locales/en.json` and `sw.json` together, in words a non-technical person knows.
- Tests use pretend cameras and microphones, off-screen, with sound sent nowhere. Ask Ano before using real ones.

**Checks that end each task:** `cd apps/desktop && go vet ./... && go test ./...`; `bun run typecheck && bun run lint && bun run test && bun run --filter=@baraza/ui test`.

## Review Focus

1. Calls on Windows, macOS and every browser are unchanged (both tasks).
2. A Linux user who is rung sees why they cannot answer, and can still decline (Task 1).
3. Turning the camera on halfway through a call, sharing a screen, and holding a call still work everywhere (Task 2).

---

### Task 1: Say so

**Files:** Modify `apps/desktop/internal/shell/calls.go`, `calls_linux.go`, `calls_linux_test.go`, `packages/ui/app/composables/useCall.ts`, `useCallSupport.ts`, `packages/ui/app/components/call/CallUnavailable.vue`, both locales, `docs/using-baraza.md` ("Calls on Linux")

- [x] **Step 1: Write the failing tests:** `CallSupport.Missing()` is `"linux"` on Linux, whatever plugins are installed; the window's reason is `"linux"` even where `RTCPeerConnection` exists; the call buttons are not offered and the explanation is; an incoming call shows the explanation and **Decline**.
- [x] **Step 2: Run them.** Expected: FAIL.
- [x] **Step 3: Implement.** The platform's answer is asked before `RTCPeerConnection`. Words: "Calls don't work in the Linux app yet. Open Baraza in a browser to call." / "Simu bado hazifanyi kazi kwenye programu ya Linux. Fungua Baraza kwenye kivinjari ili upige simu." Remove the reasons and words that can no longer be shown.
- [x] **Step 4: Run** the checks. Expected: PASS.
- [x] **Step 5: Commit** "Say that calls do not work in the Linux app yet".

### Task 2: Make them work, if they can

**Files:** Modify `packages/ui/app/composables/useCall.ts` and its tests, `apps/web/tests/calls.spec.ts`; undo Task 1's answer only if step 4 passes

- [ ] **Step 1: Explain the freeze first,** on a quiet machine: whether it happens between two WebKitGTK windows, with sound only, and when the Linux side does send. Record what stops, on which side. If it is WebKitGTK's own fault, write a small page that shows it, stop here, and tell Ano; reporting it to its makers is Ano's decision.
- [ ] **Step 2: Attach tracks when the slots are made,** for both the side that offers and the side that answers, for two people and for calls through the server. A slot with nothing to send yet starts with a silent or blank track if WebKitGTK sends a later replacement; test that before relying on it.
- [ ] **Step 3: Run the call tests** in Chromium and Firefox. Expected: PASS, with nothing changed for them.
- [ ] **Step 4: Test the real desktop app** against Chromium for 5 minutes: both see and hear each other, mute, camera off and on, leaving. Then two Linux apps. Only if all of it works, let the app offer calls where the web view is new enough, and keep Task 1's words elsewhere.
- [ ] **Step 5: Ask Ano for one call with a real camera and microphone.**
- [ ] **Step 6: Commit** "Make calls work in the Linux app", with the help page saying which systems can call.
