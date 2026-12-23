# Baraza Rebrand Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The platform is called Baraza everywhere a person or another program can see, ships as 0.2.0, and has no TDC left except where it means the Tanzania Developers Community.

**Architecture:** This is a clean-break rename, done area by area. Each task owns a disjoint set of files, so tasks in the same wave can run in parallel in one working tree. The orchestrator commits after each task. The existing suites are the safety net. The new tests pin the renamed wire names, so they fail until the rename is done and an old name can't slip back in.

**Tech Stack:** Go 1.27.5 (Echo, sqlc), Bun 1.5.0 workspaces, Nuxt 4, Wails 3.1.0, Playwright, ffmpeg, ImageMagick, rsvg-convert.

**Spec:** `openspec/changes/baraza-rebrand/design.md` and `proposal.md`. The names table and the "How the words are used" rules in `design.md` are authoritative: every task applies them, and this plan does not repeat them.

## Global Constraints

- The names table in `design.md` is the mapping. No identifier keeps a `tdc`/`TDC` form.
- `tdc` **stays** where it means the Tanzania Developers Community (prose, `tdc.or.tz`). It also stays in `openspec/changes/archive/**`, in the `docs/upgrading.md` rename section, and as a reserved username.
- Federation supports `baraza/1` only (today `SupportedVersions()` returns only `Version1`). Test fixtures that use `tdc/2`, `tdc/3` and so on become `baraza/N`.
- The desktop update manifest is named `baraza-update-manifest.json`, at `https://github.com/AnoRebel/baraza/releases/latest/download/baraza-update-manifest.json`.
- The one-line description is used verbatim: "Chat, projects, a directory and calls for any community, on a server it runs itself. Each server is a baraza, and barazas connect."
- Interface: *baraza*/*barazas* (English) and *baraza*/*mabaraza* (Swahili, class 5/6: *baraza hili*) for the community's server. Swahili *kijiwe*/*vijiwe* (class 7/8: *kijiwe hiki*) for a channel. No "room" in what people see. "Server" stays for the program or machine.
- Style: semicolons and double quotes. Commit messages describe the software and carry no task numbers or tooling references, and no Co-Authored-By or Claude-Session trailers.
- **Workers in a shared tree:** no `git stash`, `reset`, `checkout`, `restore`, `commit`, or `add`. Compare with `git show HEAD:<path> | diff - <path>`. Touch only the files your task owns. If you need a file another task owns, report it rather than editing it.
- Database tests need `BARAZA_TEST_DATABASE_URL` once Task 2 lands. Until the compose rename (Task 6) is up, point it at the existing local database, for example `BARAZA_TEST_DATABASE_URL=postgres://tdc:tdc@localhost:5432/tdc?sslmode=disable`; the value is in `.env.example`.

## Review Focus

1. **An operator's `.env` still says `TDC_DATABASE_URL`.** The server must fail at start with the usual "database.url is required" error naming `BARAZA_DATABASE_URL`, not start half-configured. This is pinned in Task 2.
2. **A peer still advertises `tdc/1`.** Negotiation fails with `ErrNoCommonVersion` and names both lists. This is pinned in Task 2.
3. **An old `tdc_…` API token or `tdcl_…` call link is presented.** It is rejected as unknown, never parsed as a valid token with a prefix stripped. This is pinned in Task 2.
4. **Swahili agreement after the noun swap.** No `seva hii`/`chaneli hii` left, and no `baraza hii`/`kijiwe hii` (wrong class). This is pinned by a check in Task 5.
5. **The v0.1.0 desktop app asks for `update-manifest.json`.** The release must not publish a file by that name. This is pinned in Task 4.

---

## Wave 0

### Task 0: Toolchain

**Files:** Modify: `mise.toml` (already edited in the tree), `package.json` (`packageManager`), `go.work`, `apps/desktop/go.mod` and `server/go.mod` if they carry a `go` or `toolchain` line below 1.27.5.

- [x] Set `"packageManager": "bun@1.5.0"` and `go 1.27.5` wherever `go 1.27.4` appears.
- [x] Run `bun install && bun run typecheck && bun run test && bun run test:go`. Expected: all pass.
- [x] Commit `mise.toml package.json go.work bun.lock` (and any `go.mod` changed): "Move to Bun 1.5, Go 1.27.5 and current tooling".

## Wave 1 (parallel: Tasks 1→2, 3, 4→4b, 6, 7)

### Task 1: Go module path and server commands

**Files:** `server/go.mod`, every `server/**/*.go` import, `server/cmd/tdc-*` → `server/cmd/baraza-*` (move the directories), `server/Dockerfile`, `server/Dockerfile.media`, `server/.air.toml` if present, `go.work`, and `.golangci.yml` if it names the module.

**Interfaces:**
- Produces: module `github.com/AnoRebel/baraza/server`, binaries `baraza-server`, `baraza-media`, `baraza-openapi-gen`, `baraza-federation-probe`, and so on. Task 2 and Task 6 refer to these names.

- [x] Rewrite the module and imports with `go mod edit -module` and a `sed` over the imports, then run `gofmt -l server`. Expected: no output.
- [x] Move each `server/cmd/tdc-<x>` to `server/cmd/baraza-<x>` (use `mv`, not `git mv`; the orchestrator stages it).
- [x] Run `cd server && go build ./... && go vet ./...`. Expected: clean. `grep -rn "AnoRebel/tdc" server` returns nothing.

### Task 2: Server wire names (after Task 1)

**Files:** `server/internal/**` (the identifiers in the design's table: config prefix and defaults, cookie, context keys, token, hook, call-link, federation-token and feed prefixes, federation versions, headers, well-known paths and signature label, delivery headers and label, notify channels, backup name and `FormatName`, authenticator issuer, push and digest text, GIF `client_key`, `TDC-LinkPreview`, reserved usernames, `x-tdc-permission`, `/usr/share/tdc`), their `_test.go` files, `server/internal/dbtest/dbtest.go`, and `.env.example`.

**Interfaces:**
- Consumes: the Task 1 module path.
- Produces: `config.EnvPrefix == "BARAZA_"`, `federation.Version1 == "baraza/1"`, and header constants `Baraza-Origin-Server`, `Baraza-Peer-Server`, `Baraza-API-Version`, `Baraza-Delivery`, `Baraza-Event`, `Baraza-Signature-HMAC`. Task 3 (types and clients) and Task 7 (docs and specs) use these exact strings.

- [x] **Write the failing tests:**
  - `config/config_test.go: TestEnvPrefixIgnoresOldName`: with `TDC_DATABASE_URL` set and `BARAZA_DATABASE_URL` unset, loading fails and the error names `BARAZA_DATABASE_URL`.
  - `federation/versions_test.go: TestOldProtocolRejected`: `Negotiate([]string{"baraza/1"}, []string{"tdc/1"})` returns `ErrNoCommonVersion`.
  - In the API-token parser's test: `TestOldTokenPrefixUnknown`, where `"tdc_" + validSecret` is rejected as unknown. The same applies to `tdcl_` call links and `tdc_hook_` hook addresses, in their own packages' tests.
  - `httpapi`: a request carrying `Cookie: tdc_session=<valid>` is unauthenticated.
- [x] Run `go test ./internal/config/ ./internal/federation/ ./internal/httpapi/ -run 'Old|Prefix'`. Expected: FAIL.
- [x] Rename every identifier in the table. Update the existing tests' expected strings to match.
- [x] Run `bun run test:go` and `bun run lint:go`. Expected: PASS. `grep -rniE "tdc" server | grep -viE "tanzania|tdc\.or\.tz|Old|tdc_test_|\"tdc\"\s*//\s*reserved"` returns only the new negative tests and the reserved username.
- [x] Regenerate the OpenAPI document with `go run ./cmd/baraza-openapi-gen` and check that its output is the only diff in the committed spec.

### Task 3: JavaScript workspaces and shared types

**Files:** `package.json` (`name`, every `--filter=@tdc/*`, `build:server`), `apps/*/package.json`, `apps/desktop/frontend/package.json`, `packages/*/package.json`, every `@tdc/` import in `apps/**` and `packages/**` (excluding `node_modules`), `bun.lock`, `tsconfig*.json`, `eslint.config.mjs`, `lefthook.yml`, `scripts/sync-version.ts`, and `packages/types/src/**` for the renamed header and prefix strings.

**Interfaces:**
- Consumes: the header and prefix strings fixed by the design's names table (no wait on Task 2).
- Produces: packages `baraza`, `@baraza/web`, `@baraza/ui`, `@baraza/types`, `@baraza/docs` and `@baraza/desktop-frontend`, and the scripts `build:server` → `bin/baraza-server`.

- [x] Rename, then run `bun install`. Expected: `bun.lock` names no `@tdc/`.
- [x] Run `bun run typecheck && bun run lint && bun run test`. Expected: PASS.
- [x] Check with `grep -rn "@tdc/" --exclude-dir=node_modules .`. Expected: nothing outside `openspec/changes/archive`.

### Task 4: Desktop app and release pipeline

**Files:** `apps/desktop/**` (except `frontend/package.json`, which is Task 3's), covering `go.mod`, `main.go`, `credentials.go`, `remotecontrol.go`, the event names `tdc:*` and the config and cache folder, `build/config.yml`, `build/darwin/*.plist`, `build/windows/**`, `build/linux/**` (the `.desktop` file renamed to `baraza.desktop`, plus Taskfile and nfpm), `build/Taskfile.yml`, `build/tdc.key.pub` → `build/baraza.key.pub`, the icons (`build/icons/tdc*.svg` → `baraza*.svg`, `appicon.icon/Assets/tdc_bubbles.svg` → `baraza_bubbles.svg`, and the hicolor set), `.github/workflows/release.yml`, `.gitignore` (the key and appimage lines), and `apps/desktop/README.md`.

**Interfaces:**
- Produces: app ID `net.anorebel.baraza`, binary `baraza`, artifacts `baraza-<version>-<os>-<arch>`, server artifacts `baraza-server-…`, image `ghcr.io/${GITHUB_REPOSITORY,,}/baraza-server`, secret `BARAZA_UPDATER_KEY`, and the manifest `baraza-update-manifest.json`.

- [x] **Write the failing test** `apps/desktop/embed_test.go: TestUpdateManifestName`. It asserts that `updateManifest` ends with `/AnoRebel/baraza/releases/latest/download/baraza-update-manifest.json`.
- [x] Run `cd apps/desktop && go test -run TestUpdateManifestName ./...`. Expected: FAIL.
- [x] Apply the renames. In `release.yml`, change every `-output` and `-manifest` path to `baraza-update-manifest.json`. No step may write `update-manifest.json`.
- [x] Regenerate the icons from `build/icons/baraza.svg`:
  - `rsvg-convert -w 1024 -h 1024` → `build/appicon.png`
  - each hicolor size → `build/linux/icons/hicolor/<N>x<N>/apps/net.anorebel.baraza.png`. Delete the `TDC.png` and `TDC.svg` copies. If `build/linux/Taskfile.yml` installs an icon named after the product, it is named `Baraza.png`.
  - `wails3 task generate:icons` for the `.ico` and `.icns` files
- [x] Run `cd apps/desktop && go test ./... && wails3 task build`. Expected: PASS, with `bin/baraza` built. Run `grep -n "update-manifest.json" .github/workflows/release.yml | grep -v baraza-update-manifest`. Expected: nothing.
- [x] Rename `build/tdc.key.pub` with `mv` to `build/baraza.key.pub`. Tell the orchestrator that Ano's local `tdc.key` must become `baraza.key`.

### Task 4b: Credentials on zalando/go-keyring (after Task 4)

**Files:** `apps/desktop/internal/credentials/credentials.go`, `credentials_test.go`, a new `filestore.go` in the same package, `apps/desktop/go.mod` and `go.sum`. Touch `apps/desktop/internal/api/service.go` only if a signature changes.

**Interfaces:**
- Keeps: `credentials.Open() (*Store, error)`, `credentials.OpenEncryptedFile(directory string, passphrase func() (string, error)) (*Store, error)`, `ErrNoStore`, and the existing `Store` methods with their signatures, so `internal/api/service.go` is unchanged.

- [x] **Write the failing tests:**
  - `TestEncryptedFileRoundTrip`: set, get, then delete through `OpenEncryptedFile` with passphrase "p". The file on disk does not contain the secret's bytes.
  - `TestEncryptedFileWrongPassphrase`: reopening with "q" returns an error, not a `not found`.
  - `TestKeyringRoundTrip`: uses `keyring.MockInit()`.
  - `TestKeyringUnavailableIsReported`: with the backend marker saying `keyring` and the keyring returning an error that is not `ErrNotFound`, `Get` returns that error rather than "no credential".
- [x] Run `go test ./internal/credentials/`. Expected: FAIL.
- [x] Implement:
  - `Open`: `github.com/zalando/go-keyring`, service `baraza`.
  - `OpenEncryptedFile`: a file in `directory`, sealed with AES-256-GCM. The key comes from argon2id (`golang.org/x/crypto/argon2.IDKey`, time 3, memory 64 MiB, threads 4) over the passphrase and a random 16-byte salt stored in the file's header. The file is written atomically (temporary file, then rename) with mode 0600.
  - A backend marker as in halyard (`~/Code/halyard/core/pkg/identity/store.go`).
  - Remove `github.com/99designs/keyring`, and run `go mod tidy`.
- [x] Run `go test ./... && go mod why -m github.com/99designs/keyring`. Expected: PASS, and "does not need module".

### Task 6: Development environment, CI and demo scripts

**Files:** `compose.yaml`, `.github/workflows/ci.yml`, `scripts/**`, `dev/**`, `data/**` if it names TDC, `apps/web/playwright*.config.ts`, `apps/web/tests/**` (only `TDC_*` variables and host names), `mise.toml` `[env]` if present, and `CONTRIBUTING.md`/`SECURITY.md` (names only; the prose is Task 7's).

- [x] Rename the compose project (`name: baraza`), the database user, password and name (`baraza`), the volumes, `/var/lib/baraza`, `BARAZA_*` everywhere, and `BARAZA_CALLS_TURN_REALM` defaulting to `baraza`. Rename `TDC_DEMO_*` → `BARAZA_DEMO_*` and `TDC_TEST_*` → `BARAZA_TEST_*` in the scripts and CI.
- [x] Run `docker compose config -q`. Expected: exit 0. Run `bash -n scripts/*.sh`. Expected: exit 0.
- [x] Start the renamed stack (`docker compose up -d database`). It creates a new, empty volume and leaves the old `tdc_*` volumes alone (do not remove them). Then run `bun run test:go` with `BARAZA_TEST_DATABASE_URL` pointing at it. Expected: PASS.

### Task 7: Documentation, specs, README text and descriptions

**Files:** `README.md` (text; the animation is Task 9's), `docs/**/*.md` (`using-tdc.md` → `using-baraza.md` with `mv`, and `docs/images/using-tdc/` → `docs/images/using-baraza/`, along with every reference to them, including `apps/web/scripts/docs-shots.ts` and `docs-screenshots.ts`, which name the guide), `docs/images/sizes.json`, `apps/docs/**` (the content config and `nuxt.config.ts` hosts → `baraza*.anorebel.net`), `openspec/specs/**` (prose and identifiers; `openspec/config.yaml` context), `NOTICE`, `CONTRIBUTING.md`/`SECURITY.md` prose, and the open change `openspec/changes/tdc-calls` → `openspec/changes/calls` (`mv`).

**Interfaces:**
- Consumes: every name in the design's table. Settings are documented as `BARAZA_*`, and headers as in Task 2's Produces.
- Produces: the `docs/using-baraza.md` path and the `docs/images/using-baraza/` folder used by Tasks 8 and 9.

- [x] Rewrite each description that presents the product as TDC's so it presents Baraza, using the one-line description where one line fits. The README opens with Baraza, what a baraza is, and TDC as the first community using it.
- [x] Add the "Moving from TDC to Baraza (0.2.0)" section to `docs/upgrading.md`. It gives the `TDC_*` → `BARAZA_*` table, says that sessions, API tokens, hook addresses, call links and calendar feeds must be reissued, that `.tdcbackup` archives do not restore, and that the desktop app is installed fresh because v0.1.0 does not update to it.
- [x] Run `openspec validate --specs && bun run build:docs && bun run format:check`. Expected: PASS. Run `grep -rniw "tdc" docs openspec/specs README.md`. Expected: only Tanzania Developers Community references and the upgrading section.

## Wave 2 (parallel: Tasks 5a, 5b, 8; after Wave 1)

### Task 5a: English interface wording and sign-in

**Files:** `packages/ui/locales/en.json`, `apps/web/app/layouts/auth.vue`, `apps/web/nuxt.config.ts` (the PWA manifest `name`, `short_name` and `description`), `apps/web/public/*` icons, `packages/ui/app/**/*.vue|ts` (only where a component hard-codes "TDC" or needs `keywords: ["server"]` on a baraza command-palette entry), and `packages/ui/locales/locales.test.ts`.

**Interfaces:**
- Consumes: `useServerInfo()` → `ServerInfo { name: string; description: string }` from `packages/ui/app/composables/useServerInfo.ts`.
- Produces: the key set that Task 5b mirrors. A key is added or removed **only** here, and listed in the report so 5b can match it.

- [x] **Write the failing test** in `apps/web` (vitest + happy-dom, beside the existing component tests), `auth layout introduces the server`. With `ServerInfo { name: "Tanzania Developers Community", description: "X" }` it renders both, and no `auth.communityName*` key. With an empty name it renders "Baraza" and the one-line description.
- [x] Run it. Expected: FAIL.
- [x] Implement `auth.vue` from `useServerInfo()`. Remove the `auth.communityName`, `communityNameShort` and `communityDescription` keys. Add `auth.barazaGloss`: "A baraza is a server your community runs. Each one is its own place, and barazas can connect."
- [x] Rewrite `en.json`: "server" becomes "baraza" where it means the community's place, "TDC" becomes "Baraza", and "room" becomes "channel" or "conversation" by context.
- [x] Regenerate the web icons from `apps/desktop/build/icons/baraza.svg` (once Task 4 has renamed it): `favicon.svg` (copy), `favicon.ico` (`magick` 16/32/48), `icon-192.png`, `icon-512.png`, `icon-512-maskable.png` (with a 10% safe-area pad) and `apple-touch-icon.png` (180).
- [x] Run `bun run --filter=@baraza/web test && bun run --filter=@baraza/ui test && bun run typecheck`. Expected: PASS. Run `grep -niE "\btdc\b|\brooms?\b" packages/ui/locales/en.json`. Expected: nothing.

### Task 5b: Swahili interface wording (after 5a's key list)

**Files:** `packages/ui/locales/sw.json` only.

- [x] **Write the failing test** in `packages/ui/locales/locales.test.ts`, `swahili uses the new nouns with their agreement`. No value in `sw.json` matches `/\bseva\b/i`, `/\bchaneli\b/i`, `/\bchumba\b/i`, `/\bTDC\b/`, `/\bbaraza (hii|hiyo|yako ya)\b/` (class 5 takes *hili/hilo/lako la*) or `/\bkijiwe (hii|hiyo)\b/` (class 7 takes *hiki/hicho*). Every key in `en.json` exists in `sw.json`, and the reverse, as the existing parity test already checks.
- [x] Run it. Expected: FAIL.
- [x] Rewrite the values: *seva* → *baraza* (with class 5/6 agreement), *chaneli*/*chumba* → *kijiwe*/*vijiwe* (class 7/8), TDC → Baraza. Mirror 5a's added and removed keys. Use *kibarazani* and "Uko baraza gani?" only in welcome and empty-state strings.
- [x] Run `bun run --filter=@baraza/ui test`. Expected: PASS. List every changed string in the report so Ano can read the Swahili.

### Task 8: Screenshots (after 5a and 5b)

**Files:** `docs/images/**/*.webp`, `docs/images/sizes.json`.

- [x] Build and serve as `docs-shots.ts` documents (see the memory note on apiBase: the server must be restarted after a rebuild). Run `bun apps/web/scripts/docs-shots.ts`. Expected: every shot is retaken, and `docs/images/sizes.json` is updated by the script.
- [x] Look at a sample (sign-in, sidebar, settings, federation) at full size. Expected: "Baraza" and the new wording, and no "TDC".

## Wave 3

### Task 9: README animation

**Files:** Create `docs/images/readme/baraza.html` (the animation source, self-contained HTML/SVG/CSS) and `docs/images/readme/render.ts` (Playwright capture → ffmpeg). Output `docs/images/readme/baraza.gif`. Modify the top of `README.md`.

- [x] Write `baraza.html` as the design's four beats on an 8-second loop, 800×360 CSS pixels, on a rounded card in the interface's primary colours (from `packages/ui/app/assets/css/main.css`), with the bubbles mark beside the wordmark. Animate with CSS only, and expose a `seek(ms)` function on `window` so the capture is deterministic.
- [x] `render.ts`: in Chromium at deviceScaleFactor 1, for each frame `i` in 0…199, call `seek(i*40)` and take a screenshot to a temporary folder. Then run `ffmpeg -framerate 25 -i f%03d.png -vf "palettegen=stats_mode=diff"` followed by `paletteuse=dither=bayer:bayer_scale=4` → `baraza.gif`, looping.
- [x] Run `bun docs/images/readme/render.ts`. Expected: `baraza.gif` is under 2 MB, `ffprobe` reports 200 frames, and the loop is seamless (frame 0 ≈ frame 199).
- [x] Above the title in `README.md`: `<p align="center"><img src="docs/images/readme/baraza.gif" alt="Barazas appearing, people talking in one, its chat, projects, directory and calls lighting up, and two more barazas connecting to it" width="800"></p>`.

### Task 10: Version, final check, outside descriptions (orchestrator)

- [x] Set `VERSION` to `0.2.0`, then run `bun run version:sync && bun run version:check`. Expected: PASS.
- [x] Run the full gate: `bun run typecheck && bun run lint && bun run test && bun run test:go && bun run lint:go && bun run format:check && openspec validate --specs`. Expected: PASS.
- [x] Run `git grep -niw tdc -- . ':!openspec/changes/archive'`. Expected: only Tanzania Developers Community references, the upgrading section, the reserved username and the negative tests.
- [x] **Milestone:** run `scripts/demo-milestone-federation-1.sh` (renamed variables). Two barazas federate on `baraza/1`. The desktop app (`wails3 dev`) starts as Baraza with the new icon.
- [x] Run `gh repo edit AnoRebel/baraza --description "<one-line description>"`. The homepage moves to `https://baraza.anorebel.net` when Ano has created that domain, and stays `tdc.anorebel.net` until then.
- [x] Commit per task in order (Tasks 1–2 can be one commit, since the server does not build between them), then archive with `openspec archive baraza-rebrand -y --skip-specs`. Do not push; Ano pushes once the docs domains exist.
