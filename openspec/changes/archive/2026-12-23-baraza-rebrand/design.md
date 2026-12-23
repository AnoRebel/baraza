## Context

"TDC" appears about 2,900 times in about 840 tracked files. Those uses fall into three groups:

- **What people read.** Interface strings in `packages/ui/locales/{en,sw}.json`, the documentation (`docs/`, including `using-tdc.md` and `docs/images/using-tdc/`), the README, the sign-in screen's fixed community text (`apps/web/app/layouts/auth.vue`, keys `auth.communityName*`), push and digest text, the authenticator issuer, and the default server name in `server/internal/config/config.go`.
- **What builds the software.** The Go module `github.com/AnoRebel/tdc/server` and its imports, the `@tdc/*` workspace packages, `server/cmd/tdc-*` commands, the desktop app's Wails configuration, icons and Linux `.desktop` file, the release workflow's artifact and image names, Taskfiles, compose, scripts, `TDC_DEMO_*`/`TDC_TEST_*` variables, and the OpenSpec specs.
- **What other programs see.** The `TDC_` settings prefix, the `tdc_session` cookie, the `tdc.*` request-context keys, the token prefixes (`tdc_`, `tdc_hook_`, `tdc_fed_`, `tdcl_`), the federation versions `tdc/1–3` and headers `TDC-Origin-Server`, `TDC-Peer-Server` and `TDC-API-Version`, the webhook delivery headers (`TDC-Delivery`, `TDC-Event`, `TDC-Signature-HMAC`) and their signature label `tdc` and component `tdc-delivery`, `/.well-known/tdc-delivery-keys`, `x-tdc-permission` in the OpenAPI document, the Postgres notify channels `tdc_events` and `tdc_private`, `.tdcbackup` archives, the desktop application ID `net.anorebel.tdc`, the update feed, the `TDC_UPDATER_KEY` secret and `tdc.key`/`tdc.key.pub`.

The database schema contains no TDC names. The logo, two overlapping conversation bubbles, has no lettering in it.

Nobody outside the project runs a server or the desktop app yet, and the GitHub repository is already renamed to `AnoRebel/baraza`.

## Goals / Non-Goals

**Goals**

- The product introduces itself as Baraza everywhere, and nothing a person or a program sees says TDC unless it means the Tanzania Developers Community.
- *Baraza* is learnable by people who do not speak Swahili.
- Every identifier is renamed in one release, with no compatibility code left over.

**Non-goals**

- A new logo, colours or typography. The bubbles mark and Crystal Neuo's materials stay.
- Renaming internal vocabulary. Code, database tables, room kinds and API paths keep `server`, `room` and `channel`; only identifiers that contain `tdc` change.
- Monetisation, trademark registration, buying domains.
- Rewriting history: git history and archived OpenSpec changes keep TDC.

**Anti-goals.** These would mean the rename failed even if every test passed:

- An English speaker who cannot tell what a baraza is on their first visit.
- Swahili text whose words no longer agree with the new nouns. "Seva hii" becomes "baraza hili", and a kijiwe takes "hiki", not "hii".
- A leftover `tdc` that a person or another program can see.

## Approaches considered

1. **Clean break.** Rename everything at once and say so in the release notes. **Chosen:** no one else runs it, so it costs nothing in practice, and no names are left behind.
2. **Rename with a grace period.** Read `TDC_*` with a warning, accept the old cookie and `tdc/N` for a release or two, and bridge the desktop update feed. Rejected: it is code that exists only to be deleted, and it protects installs that do not exist.
3. **Rename only what people see.** Rejected: anyone setting up a server, writing an integration or federating would still meet TDC, which works against a brand of its own.

For the vocabulary, Swahili words in every language were considered and rejected: one new noun is learnable, three is a language. So was *baraza* in Swahili only, which is the weaker brand. The chosen split is *baraza* everywhere, *kijiwe* in Swahili only, and plain English otherwise.

## Decisions

### Names

| Today | Becomes |
|---|---|
| TDC (the product) | Baraza |
| `github.com/AnoRebel/tdc/server` | `github.com/AnoRebel/baraza/server` |
| `tdc` root package, `@tdc/{web,ui,types,docs}` | `baraza`, `@baraza/{web,ui,types,docs}` |
| `server/cmd/tdc-*` | `server/cmd/baraza-*` |
| `TDC_*` settings, `TDC_DEMO_*`, `TDC_TEST_*` | `BARAZA_*`, `BARAZA_DEMO_*`, `BARAZA_TEST_*` |
| `tdc_session` | `baraza_session` |
| `tdc.user` and the other context keys | `baraza.user` and so on |
| token prefixes `tdc_`, `tdc_hook_`, `tdcl_` | `baraza_`, `baraza_hook_`, `baraza_link_` (`tdc_fed_` was only the federation demos' database prefix, now `baraza_fed_`) |
| `tdc/1` (the only version spoken; `tdc/2`–`/99` appear only in test fixtures) | `baraza/1` |
| `TDC-Origin-Server`, `TDC-Peer-Server`, `TDC-API-Version` | `Baraza-Origin-Server`, `Baraza-Peer-Server`, `Baraza-API-Version` |
| `TDC-Delivery`, `TDC-Event`, `TDC-Signature-HMAC`, label `tdc`, component `tdc-delivery`, `User-Agent: TDC-Delivery/1` | `Baraza-Delivery`, `Baraza-Event`, `Baraza-Signature-HMAC`, label `baraza`, component `baraza-delivery`, `Baraza-Delivery/1` |
| `/.well-known/tdc-delivery-keys` | `/.well-known/baraza-delivery-keys` |
| `x-tdc-permission` | `x-baraza-permission` |
| `tdc_events`, `tdc_private` | `baraza_events`, `baraza_private` |
| `tdc-<time>.tdcbackup` | `baraza-<time>.barazabackup` |
| default server name `TDC`, authenticator issuer `TDC` | `Baraza` |
| default description "A Tanzania Developers Community server" | "A community on Baraza" |
| `buildinfo.ProtocolVersion` `tdc/1` | `baraza/1` |
| `/usr/share/tdc/web` | `/usr/share/baraza/web` |
| `net.anorebel.tdc`, `tdc.desktop`, icon files | `net.anorebel.baraza`, `baraza.desktop`, icons renamed to match |
| desktop artifacts `tdc-<version>-…`, server `tdc-server-…`, image `…/tdc-server` | `baraza-…`, `baraza-server-…`, `ghcr.io/anorebel/baraza/baraza-server` |
| `TDC_UPDATER_KEY`, `tdc.key`, `tdc.key.pub` | `BARAZA_UPDATER_KEY`, `baraza.key`, `baraza.key.pub`, with the same key material |
| `docs/using-tdc.md`, `docs/images/using-tdc/` | `docs/using-baraza.md`, `docs/images/using-baraza/` |
| docs at `tdc.anorebel.net`, `tdc-beta.…`, `tdc-dev.…` | `baraza.anorebel.net`, `baraza-beta.…`, `baraza-dev.…` |
| every `github.com/AnoRebel/tdc` URL, including the desktop module `…/tdc/apps/desktop` and the update manifest address in `apps/desktop/main.go` | `github.com/AnoRebel/baraza` |
| `/.well-known/tdc-federation`, the federation signature label | `/.well-known/baraza-federation`, `baraza` |
| calendar-feed prefix `tdcf_` | `baraza_feed_` |
| export formats `tdc.directory.{agreement,profile}/1` | `baraza.directory.{agreement,profile}/1` |
| backup `FormatName` `tdc-backup` | `baraza-backup` |
| Wails events `tdc:*`, keyring service, config and cache folder `tdc/` | `baraza:*`, `baraza`, `baraza/` |
| `User-Agent: TDC-LinkPreview` | `Baraza-LinkPreview` |
| reserved username `tdc` | `baraza` (and `tdc` stays reserved so nobody impersonates the old name) |

`Negotiate` stops accepting `tdc/*`.

### How the words are used

- **Baraza** with a capital letter is the product: "Baraza desktop", "Baraza is free software".
- **a baraza** in lower case is a server, meaning the place a community runs: "Join a baraza", "This baraza", "People on other barazas". In Swahili: *baraza hili*, *mabaraza mengine*.
- **"server" stays** where it means the program or the machine: hosting documentation, `baraza-server`, settings such as `BARAZA_SERVER_ADDRESS`, and the API.
- **The gloss.** The first time a person meets the word, it comes with a plain explanation. That happens on the sign-in screen and in the desktop app's "add a baraza" step, for example: "A baraza is a server your community runs. Each one is its own place, and barazas can connect." The help docs say the same. Searching the interface for "server" finds baraza entries.
- **Kijiwe** is the Swahili interface's word for a channel, *vijiwe* in the plural, and it takes class 7/8 agreement: *kijiwe hiki*, *vijiwe vyote*. English keeps *channel*.
- **"Room" leaves the interface.** Strings that say room say *channel* or *kijiwe*, or *conversation* where the thing may be a direct message, a project or an event.
- **The phrases** *kibarazani* and "uko baraza gani?" are for the Swahili interface's voice, on welcome and empty states. They never go on button labels.

### Sign-in introduces the server

`auth.vue` stops using the `auth.communityName`, `communityNameShort` and `communityDescription` keys. It shows the server's configured name and description, which `/api/server` already returns (`useServerInfo`). Where neither is set, it shows "Baraza" and the product's one-line description. TDC's own server sets "Tanzania Developers Community" in its settings.

### Descriptions

Every description that presents the product as TDC's is rewritten to present Baraza, with TDC only as an example. That covers the README, the docs' intros, the package and desktop app descriptions (`config.yml`, `.desktop`, `Info.plist`, the MSIX manifest), the PWA manifest, the sign-in fallback and the GitHub repository's description and homepage.

The one-line description, used wherever one line fits:

> Chat, projects, a directory and calls for any community, on a server it runs itself. Each server is a baraza, and barazas connect.

### Icons and screenshots

- **Icons.** The mark stays the same, and every icon is regenerated from the one source SVG, renamed `baraza.svg`. That covers `appicon.png`, the `.ico`, `.icns` and `Assets.car` (`task generate:icons`), the Linux hicolor sizes under `net.anorebel.baraza*` (the `TDC.png` copies are replaced by their Baraza names), the web favicon, the apple-touch and PWA icons.
- **Screenshots.** All the guide screenshots are retaken with `apps/web/scripts/docs-shots.ts` once the interface is renamed, so none of them shows TDC or the old wording.

### README animation

A GIF, centred at the top of the README above the title. In about eight seconds, on a loop, it tells the product's story:
1. One baraza appears as a bench-shaped node, with people arriving and messages passing between them.
2. Chat, a project board, the directory and a call light up in turn as small panels.
3. Two more barazas appear and connect to the first, and a message crosses between them.
4. The wordmark "Baraza" settles underneath.

It is drawn in the interface's own colours, on a solid rounded card so it reads in both GitHub themes. It is made as an HTML/SVG animation in `docs/images/readme/`, captured frame by frame with Playwright and encoded with ffmpeg using a generated palette. It stays under about 2 MB. The source stays beside the GIF, so the animation can be re-rendered.

### Local development

The compose project, database names (`tdc-database-*`) and demo variables are renamed. Existing local volumes are left in place and not deleted, so the first start after the rename shows an empty database. The contributing guide says how to remove the old volumes.

### Outside the repository (Ano's steps)

1. Add the `BARAZA_UPDATER_KEY` secret, with the same value as `TDC_UPDATER_KEY`. Remove the old one once a release has been signed with the new one.
2. Rename `tdc.key` to `baraza.key` locally. The ignore entry changes with it.
3. In Cloudflare and Dokploy, add `baraza.anorebel.net` (and `-beta` and `-dev` when those apps exist) to the docs app, and redirect the `tdc*.anorebel.net` hosts to them.
4. ~~Re-point the local `origin` remote.~~ Done.
5. Push when the domains in step 3 exist. Nothing in this work pushes; the docs app rebuilds from `dev`, and pushing before then would deploy links to hosts that are not there yet.

### Order of work

1. The toolchain update already in the working tree (`mise.toml`) is its own commit, first. `packageManager` becomes `bun@1.5.0` and `go.work` becomes `go 1.27.5`. Crystal Neuo 4.12.2 needs nothing: its regenerated materials are identical.
2. The rename, then the descriptions, icons and screenshots, then the README animation.

### Existing installs and version

The v0.1.0 desktop app is deliberately given no path forward. Baraza publishes its update manifest under a new file name, `baraza-update-manifest.json`, so the old app's request for `update-manifest.json` finds nothing and it never installs a build that runs as a different application. Old installs are replaced by hand. `.tdcbackup` archives do not restore. This ships as **0.2.0**.

### Release note

`docs/upgrading.md` gets a section for the rename. It lists every new setting name and explains that sessions, API tokens, hook addresses, call links and calendar feeds have to be reissued. Releases are written from commit messages, so this file is the lasting record, and the final grep allows it.

### Verification

When the work is finished, `git grep -i tdc` returns only:
- the Tanzania Developers Community as an example (`tdc.or.tz` and prose about TDC)
- archived OpenSpec changes
- the release note that describes the rename

That check is run once, at the end. Nothing stays behind to guard it, because nothing will add the name back. The usual suites, `openspec validate --specs`, the translations test and a release rehearsal must pass. The desktop app must start and update from the new feed.

## Risks / Trade-offs

- **The Swahili wording needs a native read.** The builder renames nouns and fixes their agreement, and Ano reviews `sw.json` before release.
- **Wire-name renames touch tests that assert exact strings**, for example federation negotiation, delivery signatures and token parsing. These are mechanical, but they are spread across the code, so the work goes area by area with the suites run after each one.
- **The rename touches almost every file at once**, so this change should not run in parallel with other work on `dev`. It lands as one series of commits, and other branches rebase onto it afterwards.

## Left to the builder

- Exact interface wording, apart from the rules above.
- The order of the work and how it is split into commits.
- Translation key names that contain `tdc`.
- Renaming the open `tdc-calls` change. The archived changes stay as they are.
