# "What's new": tasks

Spec: design.md beside this file. Branch `update-news`, cut from `dev`.

## Constraints
- Nothing is downloaded (unless "Download an update as soon as one is found" is on) or installed without a yes.
- Words are shown as text, never as HTML or Markdown.
- Every word on screen in English and Swahili, plain, no technical terms. Baraza takes "li-" in Swahili.
- The web's first load may not pass 228 KB (227.1 used): the window is loaded only when it is to be shown.
- The desktop's updater never shows words whose signature does not hold; the window still comes, without them.
- Tests: only what a change touches, Chromium only, under ten minutes. The full set runs on GitHub.

## The file
`whats-new.json` in the project's root, newest first:

    [{ "version": "0.3.0", "date": "2027-01-15",
       "en": { "new": ["…"], "better": ["…"], "fixed": ["…"] },
       "sw": { "new": ["…"], "better": ["…"], "fixed": ["…"] } }]

Good when: versions are plain `x.y.z`, unique and falling; the date is a date; for each group both languages have the same number of lines; at least one line in all; a line has 1–200 characters, no line breaks and no `<`; at most 12 lines a group.

The published `baraza-whats-new.json` is `{ "words": "<the file, as text>", "signature": "<base64>" }`. The signature is ed25519, with the update key, over the bytes `baraza whats-new v1\n` followed by the bytes of `words`. At most 256 KB.

## Review focus
- An old signed file served again: it holds no words for the version offered, so the window comes without words, never with another version's under this one's name.
- The words cannot be fetched (offline, 404, slow): the window comes within five seconds without them.
- Somebody several versions behind sees each version since theirs, newest first, and none newer than the one offered.
- Clock put back, or the laptop closed for a week: "Later" neither asks at once again and again, nor never.
- Two windows wanting the screen: a tour, a call, a dialog or typing wins; the update window comes when they are over.

## Task 1: the words, their signature and the release
Files: create `whats-new.json`; `apps/desktop/internal/whatsnew/{whatsnew.go,whatsnew_test.go}`; `apps/desktop/cmd/whats-new/main.go`; change `.github/workflows/release.yml`, `apps/desktop/README.md`.
Produces: `whatsnew.Parse([]byte) ([]Version, error)`, `whatsnew.Sign(words []byte, key ed25519.PrivateKey) ([]byte, error)`, `whatsnew.Open(published []byte, publicKeyPEM []byte) ([]Version, error)`, `whatsnew.Between(all []Version, after, upTo string) []Version`. `Version{Version, Date string; En, Sw Lines}`, `Lines{New, Better, Fixed []string}`, JSON names as in the file.
- [x] 1.1 Failing tests: each rule of "Good when" refused by name; a signed file opens; a changed byte, another key, a missing first line in what was signed and an over-large file do not; `Between("0.2.0","0.4.0")` gives 0.4.0 then 0.3.0; the project's own `whats-new.json` is good and has words for `VERSION`.
- [x] 1.2 Build the package and the command: `whats-new check -version X`, `whats-new sign -key FILE -out FILE`, `whats-new notes -version X` (English Markdown with the three headings, empty ones left out). The key is read as Wails' own command reads it.
- [x] 1.3 Release: the `version` job runs `check`, so a release without words stops before anything is built; `publish` writes and opens again `artifacts/baraza-whats-new.json` before the checksums; `notes` goes above "What changed since" on the release page.

## Task 2: the desktop: when to say it
Files: `apps/desktop/internal/updater/{service.go,settings.go}` + tests, `apps/desktop/main.go`.
Produces: `State.News []whatsnew.Version`, `State.Offer bool`; `Service.LaterUpdate()`, `Service.SkipUpdate()`; event `baraza:update-offered`.
- [ ] 2.1 Failing tests, with the words' address beside the manifest's (same folder, `baraza-whats-new.json`): a check that finds a version fills `News` with what is since ours; unsigned, missing, late (5 s) or too large words leave `News` empty and no `Problem`; an automatic check that finds one sets `Offer`; "Later" clears it and asks again after a day or at the next start; "Skip" clears it for that version and for good, until a newer one; a check by hand offers even a skipped version; "Only when I ask" never offers by itself, with "check shortly after starting" switched off by it too; a change of how often takes effect at once, without a restart.
- [ ] 2.2 Build it. What was put off or skipped is kept with the update settings; a file without them still opens. One loop for the schedule, always running, reading the settings each time it wakes and whenever they are saved.
- [ ] 2.3 If the window is hidden when an offer comes, one notification: "Baraza 0.3 is ready"; opening it shows the window.

## Task 3: the window, and the web
Files: create `packages/ui/app/components/UpdateNews.vue`, `packages/ui/app/composables/useQuietMoment.ts`, tests; change `apps/web/app/components/UpdatePrompt.vue`, `apps/web/nuxt.config.ts`, `apps/web/app/service-worker/sw.ts`, both locales; `apps/web/tests/update.spec.ts`.
Produces: `<UpdateNews :version :news :busy>` with slots for progress and buttons, and `useQuietMoment(): Ref<boolean>`, true when nobody has typed for 5 s, no text box holds the keyboard with words in it, no call is on, and no other dialog, menu or tour is open.
- [ ] 3.1 Failing tests: the window's title, groups with empty ones left out, versions newest first with a heading each when there are several, Swahili when the app is in Swahili, `<b>` shown as typed; Escape is "Later"; the keyboard starts on the window and goes back after; it does not open during a call, a tour, another dialog or typing, and opens after. Web: the new version's `/whats-new.json` is asked for past every kept copy; with words since ours the window, without them the strip as today; once for a version in a visit; "Reload now" applies the update and what was typed is kept.
- [ ] 3.2 Build it. The build puts `whats-new.json` among the web app's own files, outside what the service worker keeps.

## Task 4: the desktop's window, Help and the guides
Files: `apps/desktop/frontend/app/composables/useUpdates.ts`, `apps/desktop/frontend/app/pages/updates.vue`, the desktop's root component, `packages/ui/app/pages/help/whats-new.vue`, both locales, `docs/using-baraza.md`, `docs/hosting.md` if it speaks of updates.
- [ ] 4.1 Failing tests: "Update now" downloads with progress and then says "Restart and update"; a copy that cannot update itself gets "Open the download page"; "Later" and "Skip this version" call the service; the Updates page shows the same words.
- [ ] 4.2 Build it, on every page of the desktop app, signed in or not.
- [ ] 4.3 Help → "What's new": every version up to the one running, from the app's own copy.
- [ ] 4.4 Guides and, if the help menu's picture changes, its screenshot.
- [ ] 4.5 Try the real Linux app off-screen against a local signed list (`BARAZA_UPDATE_MANIFEST`), with a key made for the test.
