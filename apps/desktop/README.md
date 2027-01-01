# The desktop client

The same interface the browser shows, in a native window — plus the things a
browser will not do: notifications that survive the window being closed,
credentials in the operating system's keychain, a tray icon that keeps the
unread count in front of you.

Everything a person reads and types comes from `packages/ui`, the shared Nuxt
layer. Only how bytes reach the server differs between the two clients, so
they cannot drift apart by accident.

That includes every screen. The pages live in `packages/ui/app/pages`, and this
client keeps only what is genuinely its own: the server picker, the appearance
and updates screens, and its sign-in page, which offers the keychain and hands a
provider's sign-in to the system browser (`internal/api/provider.go` waits for
it to come back). A page an application defines at the
same path wins over the layer's, which is how both clients keep their own
sign-in. The settings page's device-specific section works the same way: it
renders `DeviceSettings`, which the layer ships empty and each client replaces
with its own — push notifications on the web, and here the server, system
notifications, the window and updates.

## Building it

You need [Go](https://go.dev) 1.27, [Bun](https://bun.sh), and the Wails CLI:

```sh
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.2.0
wails3 doctor    # names anything missing for your platform
```

On Linux the webview is GTK 4 and WebKitGTK 6.0. Debian and Ubuntu:

```sh
sudo apt install libgtk-4-dev libwebkitgtk-6.0-dev
```

The build for older distributions uses GTK 3: install `libgtk-3-dev` and
`libwebkit2gtk-4.1-dev`, and add `-tags gtk3` to the build.

Then, from this directory:

```sh
bun install                       # once, from the repository root
bun run --cwd frontend build      # the frontend, which the binary embeds
go build .                        # the application
```

The order matters. The Go build embeds `frontend/dist`, so building the
binary before the frontend fails with a message about a missing directory
rather than anything about the frontend.

## Developing

```sh
go run github.com/wailsapp/wails/v3/cmd/wails3 dev
```

The CLI is always run this way, here and in every Taskfile command, so it is
exactly the version `go.mod` names: an installed `wails3` drifts from the Go
library and the runtime package, and the three must match. Its build is
cached, so it costs a moment only the first time.

Which runs the Go application and the Nuxt dev server together, and reloads
the window when either changes. The frontend serves on the port in
`WAILS_VITE_PORT`, defaulting to 9245.

## What the binary contains

`main.go` embeds the built frontend with:

```go
//go:embed all:frontend/dist
```

The `all:` prefix is not decoration. Go's embed skips files whose names begin
with an underscore, and Nuxt writes its JavaScript to `_nuxt` and its
translations to `_locales` — so without it the binary carries an `index.html`
that references nothing it holds. That failure builds cleanly, ships, and
shows up as a window opening onto a blank page.

`embed_test.go` holds the build to it, so the prefix cannot be lost in an
edit without a test saying so:

```sh
go test ./...
```

## Choosing a server

Baraza is self-hosted, so this application is installed once and pointed at
whichever server its owner belongs to — which the web client never has to ask,
being served by the server it talks to. The first screen is that question, and
`internal/api/address.go` decides which answers are acceptable.

One rule: **a server reached over plain HTTP must be on this machine.** The
session cookie and every message travel over that connection, and on a network
somebody else can see, plain HTTP hands all of it to anybody on the same wire.
Loopback is exempt because there is no wire — and refusing it would make trying
this out impossible without first arranging a certificate.

The check lives in `UseServer`, not in the interface. These are bindings a
program can call directly, so a check anywhere else is one that can be skipped.

A bare host becomes `https://`, because somebody typing the name of their
server has not mistyped it by leaving off the scheme. What it will not do is
silently upgrade an address written explicitly as `http://`: quietly changing
what somebody asked for is how people end up trusting the wrong thing.

### More than one

Somebody may belong to their community's server and their employer's. Each gets
its own cookie jar, so switching is picking a different session rather than
signing in again — and one server's cookie never reaches another, which a
shared jar would do. Removing a server takes its session with it: re-adding it
starts signed out rather than silently resuming, which on a shared machine is
the difference that matters.

## The tray

What makes closing the window different from quitting. The menu carries the
few things somebody wants without looking at the application: bring it back,
silence it for a while, go straight to a conversation, add a server or a
channel, or leave.

Every item does something. A tray menu listing what an application might one
day do teaches people not to open it.

The mute options are flat rather than a submenu, and deliberately so: this menu
is rebuilt whenever the unread count or the conversations change, and nested
items do not survive that round trip over D-Bus — they arrive as an empty
submenu. Three items at the top level cost a little height and actually work.

Muting offers fifteen minutes, an hour, or until tomorrow, and says how long is
left. A meeting is why somebody reaches for it, and an application offering only
"off" would leave them silent for a week without noticing. "Until tomorrow"
means local midnight rather than twenty-four hours, which would run through most
of the next working day.

### The icon

Two icons, from `build/icons/*.svg` — run `sh build/icons/generate.sh` after
changing the artwork, and commit the result so a checkout builds without
librsvg.

The tray one is a single colour, because a tray sits on a panel whose colour
this application cannot read. It is drawn in **white**, not `currentColor`:
`currentColor` has no value when an SVG is rendered on its own and falls back
to black, which on a dark panel is an invisible icon — and that is exactly what
shipped the first time, confirmed by reading the pixmap off the bus as black at
12% opacity.

The two bubbles are outline-and-solid rather than two solids, because at
sixteen pixels two solid shapes merge into a blob.

White suits the dark panels that are the common case and nearly vanishes on a
light one. A single-colour glyph cannot suit both, and on Linux there is no
second slot to offer — Wails's dark-mode tray icon simply replaces the first.

### The name

The tray is labelled **before** it starts. On Linux the label at that moment
becomes the StatusNotifierItem's `Id`, `Title` and `ToolTip` together, and
Wails fills an empty one with the literal `Wails` — which is what panels showed
on hover until it was set. The `Id` cannot change afterwards.

On Linux the label is also the heading of the hover text, with the tooltip as a
line beneath it. So the label always carries the name, `Baraza`, with the unread
count beside it, and the tooltip is left empty rather than repeating it. macOS draws the label beside the icon, so it
gets the bare count; Windows has no label and uses the tooltip.
`shell.trayText` holds the rule for all three.

Some panels — waybar among them — do not draw the picture the tray sends but
look its `Id` up in the icon theme, and show a placeholder when nothing is
called that. So the glyph is also installed as `Baraza` in `hicolor`, at every
panel size plus a scalable copy. The deb and rpm ship it and refresh the icon
cache on install and removal; an AppImage, a tarball or a development build
installs nothing, so the application writes it into the person's own theme
(`$XDG_DATA_HOME/icons/hicolor`) when it starts — skipping anything a package
already provides identically, and replacing a copy that has gone out of date.

To see what a panel sees, read the item off the bus while the application runs:

```sh
busctl --user get-property org.kde.StatusNotifierWatcher /StatusNotifierWatcher \
  org.kde.StatusNotifierWatcher RegisteredStatusNotifierItems
busctl --user get-property <service> /StatusNotifierItem org.kde.StatusNotifierItem Id
```

## Starting, and where the window goes

Two choices, neither on unless somebody turns it on: open at login, and open to
the tray rather than to a window. An application that added itself to a login,
or opened invisibly, without being asked has taken a decision about somebody's
machine that is not its to take.

An AppImage is registered to open at login under its own file name
(`internal/shell/autostart.go`), because the program inside it is somewhere else
at every start. Where no tray appears, the window is shown even when opening
hidden was chosen.

Opening hidden is read before the window is created, because a window created
visible and then hidden flashes on screen — which is exactly what somebody
choosing it asked not to happen.

The window's last position and size are remembered, and checked against the
connected displays before being used. A position remembered from a docked
laptop is off-screen on a train, and a window restored to it is one nobody can
see or reach.

What is checked is not whether the window fits but whether enough of it can be
**grabbed**: a strip along the top, which is what somebody actually takes hold
of, overlapping a screen by at least a third of the window's width. Judging by
total area accepts a window pushed up so far that only its lower half shows —
plenty of pixels on screen, and no title bar to drag it back by.

Saving is debounced by a second: dragging a window emits an event per frame,
and this is a file.

## Updates

Three separate steps, and deliberately so: checking says what exists,
downloading prepares it, and installing replaces what somebody is running.
Nothing moves to the next step on its own.

An update is installed only when it was signed with the key whose public half is
built into the application (`build/baraza.key.pub`). Anything else is refused,
and somebody is told why. A build without that key says updates are switched off,
offers to check anyway, and links to the releases page. [How the client
updates](#how-the-client-updates) has the details.

Checking works whether or not installing does. Knowing a newer version exists
is the difference between updating by hand and not knowing there is anything to
update to.

How often is somebody's choice — on launch, daily, weekly, or only when asked —
because a check tells the release server that Baraza is installed here and which
version. When the last check happened is kept by Go rather than the interface,
so settings arriving from the webview cannot claim a check that never was.

## Translucency

The window can show a little of what is behind it. The choice takes effect when
Baraza is reopened, because whether a window can be translucent is settled when
it is created. Linux needs four things for it, all in
`internal/shell/appearance.go` and `windowstyle_linux.go`:

- a solid window is created solid, since one able to be translucent loses the
  background GTK paints behind its menu bar
- the menu bar is given the theme's own colours, so a translucent window's is
  still readable
- the window is kept clear above a person's own `gtk.css`, which would
  otherwise paint it solid
- the alpha is applied again once the page has loaded, because WebKitGTK
  replaces it with an opaque colour of its own while loading a dark page

What shows through can be blurred too. No desktop lets an application choose how
strongly, so there is no slider for it:

- **Linux** — GTK passes a `backdrop-filter` on the window to desktops that offer
  `ext-background-effect-v1`, such as Hyprland and niri. Where the desktop or the
  GTK version has neither, and in the GTK 3 build, the setting is greyed out and
  says so. Hyprland blurs only when
  asked, so there the setting decides both ways.
- **macOS and Windows** — the system's own styles, offered as a choice:
  `NSVisualEffectView` materials and the Windows 11 backdrops.

The window itself is left clear and the page is the only tint, so the number
somebody chose is the number they get. It stops at 65%: below that the main text
falls under 4.5:1 over a black or white desktop in some theme. Faint text needs
up to 94%, so under that it takes the full text colour.

The page paints the theme colour _at_ that alpha rather than painting nothing:
the shared stylesheet draws the body with `var(--app-ground, var(--background))`
and this client sets `--app-ground` to a `color-mix` of the theme colour.
Painting nothing was the first attempt and it broke light mode, showing dark
text on whatever WebKitGTK clears to.

Only the body is tinted. Cards, dialogs and the sidebar keep their own opaque
surfaces, so text always sits on something solid.

Focus rings are drawn without the shared stylesheet's outline offset. That gap
shows the surface behind a control on a solid page, which is right — and shows
the _desktop_ through a translucent window, which makes the ring read as a
stray box floating beside what it marks.

## Asking first

Anything that loses something asks, and says what would be lost rather than
only whether to continue. "Are you sure?" is a question nobody can answer;
"the link stops working and whoever holds it cannot join" is.

Cancel takes focus, so a reflexive Enter is the safe answer.

Quitting is a request rather than an instruction. The menu item and the tray
both emit it, the interface checks whether anything is unsent and asks, and Go
ends the application only once it answers — neither side can decide alone,
because only one knows the state and only the other can act on it.

Closing the window asks once, the first time. For a chat client left open all
day, closing usually means "off my screen"; for somebody who opens it to read
something, it means done. Neither is guessable, so it asks and then does what
was chosen. **Keep it running** has focus, and Escape is not an answer: the
window stays open and the next close asks again. Without a tray it always quits, whatever was chosen — hiding a
window with no icon to bring it back leaves an application somebody can neither
see nor stop.

## One instance

Launching Baraza again means "show me Baraza", not "give me a second copy". Two
copies would hold two sessions, two trays and two sets of notifications for one
person, and their unread counts would disagree.

A second launch raises the first window and exits, so pressing a launcher icon
while the application is minimised does what somebody meant.

## Notifications

Two kinds, both shown for the same message. The interface has its own — a bell
with a count and a panel — and those work exactly as they do in a browser.
System notifications are the other kind: the ones that arrive when nobody is
looking at the application, which is most of the time and the reason for
installing it rather than keeping a tab open.

Both, because somebody who dismissed a banner without reading it has not read
it, and a count that left it out would be lying.

Permission is asked for when somebody turns notifications on, not at startup.
An application that asks before it has shown anybody anything is asking about
something they have no opinion on yet, and the usual answer to that is no —
which on some platforms cannot be undone from inside the application.

Pressing one opens the conversation it was about. On Windows and macOS the room
and message travel inside the notification and come back on activation, so one
pressed after a restart still knows where it was going.

Quiet hours are respected by not overriding them: notifications go out at
ordinary priority rather than time-sensitive, because whether a message is
worth interrupting for is a judgement the person made about their own
attention.

Which messages have one is the server's to say, for every conversation somebody
is in: it sends the application a notice of each. A server too old to do that
sends only the messages of conversations opened since the application started, and
the choices made for them are applied here.

The title says who wrote and in which channel, "Amina · general", and in a direct
conversation only who. With message text hidden the channel is not named either:
it may be a private one.

Connecting again after the connection was lost, the application says when it was
last known to be alive, by the server's clock, and is sent one notice for each
conversation with messages that were missed and are still unread. Its notification
shows the newest and says how many there were. A message it has already told of is
left out. Nothing is asked for on the first connection after a start, a sign-in or
a change of server.

For two seconds after connecting, or until the interface has said what is in front,
a notification waits, so that there is none for the conversation being read.

A message's notification has a box to answer in, so the next message does not
replace it: what somebody has half typed there is the system's, and would be
gone. The first is shown at once, and what comes in the same conversation (or
thread) soon after is gathered into one more: after ten seconds, then less
often, up to once a minute while it goes on. A direct conversation stays at ten
seconds, and a message that names the person does not wait for that at all. Those of a
conversation are taken down together when it is opened, or when one of them is
answered or marked as read. One goes when its message is deleted, and any others
told in the same one go with it. A message that expires is not heard of, so its
notification stays. Nothing is shown for the conversation in front of somebody,
as long as the window is the one they are using. One with nothing to type in,
because message text is hidden, is replaced by the next. Windows offers no way
to take one down.

On Linux the application talks to the desktop's notification service itself.
The box is KDE's `inline-reply`, which is in no specification; Plasma,
SwayNotificationCenter and Quickshell have it. Elsewhere Reply is a button that
opens the conversation. What a notification is about is not sent with it, so
one from an earlier run would do nothing. On quitting, everything that can be
answered is taken down, and every call. One stays only if the application was
ended without quitting or the service did not answer within a second.

## Identity

`net.anorebel.baraza`, everywhere: the bundle identifier, the GTK application id,
the Wayland surface's app_id, the name the icons are installed under, and the
desktop entry's `StartupWMClass`. Only the keychain has another: its entries are
under `baraza`, with the server's address.

They have to agree. When they do not, a desktop environment cannot match the
running window to the entry that launched it — the application shows up as a
second, nameless icon, and pinning it to a dock pins something that never
lights up.

It was not always one name. Wails built the id as `org.wails.<Name>` and did
not expose it, so the window reported `org.wails.baraza` and `StartupWMClass` had
to say so too. Since beta.23 the id is an option, and all of it says the same
thing.

The value is case-sensitive, and worth reading off a running window rather than
assuming — `hyprctl clients` on Wayland, `xprop WM_CLASS` on X11. The
application is named "Baraza"; the id is lowercase.

The per-platform metadata — the Windows version resource and installer, the
macOS `Info.plist`, the Linux package's vendor and description — is generated
from `build/config.yml` by `wails3 update build-assets`. That command overwrites
the hand-edited files too, so rather than running it in place, generate into a
scratch directory and copy across only what changed:

```sh
wails3 update build-assets -config build/config.yml -dir /tmp/assets -name baraza -binaryname baraza
diff -r build /tmp/assets
```

Until that was done the Windows installer said "My Product" by "My Company",
and the macOS 26 icon was built from the Wails logo the template ships in
`appicon.icon`. `Assets.car` is rebuilt from `appicon.icon` on macOS during
the build; where it is absent, macOS falls back to `icons.icns`.

## Staying signed in

For somebody who ticks "Keep me signed in on this machine", the session the
server issued is kept per server, with the time it ends. Never the password: a
session can be ended from another device and expires on its own, and a password
is the account until it is changed. Earlier versions kept both; the first start
of this one writes every entry again without the password.

It goes in the operating system's keychain: Keychain on macOS, Credential
Manager on Windows, Secret Service or KWallet on Linux. Encrypted at rest, and
unlocked by the person's own login. `servers.json` says only whether there is
one that may be used, and that is written before the keychain is touched: a
session somebody signed out of is not used again, even if the keychain refused
to let go of it.

The webview never sees it. The server puts the session in its answer to a sign-in
too, for programs that keep it themselves; Go takes it out before it hands the
answer on. `Recall` returns the username and whether the box was ticked, and
`SessionHere` whether there is a session and whose.

A keychain that is locked may ask for its password, for as long as somebody
takes. Nothing waits for that but what needs it: after a few seconds the
application opens signed out, and signs in once the keychain is unlocked.

### When there is no keychain

Some machines have none: a bare window manager, a session reached over SSH, a
keyring service that is installed but not running. On those, **nothing is
written**. The application says so in words, offers to carry on signing in each
time, and offers a file encrypted with a passphrase for somebody who would
rather be remembered.

What never happens is a quiet fall back to something weaker. `keyring`'s own
default backend list ends with a file backend chosen automatically when no
keychain is present, which would write a session to disk on exactly the
machines least able to protect it — so this names the backends it will accept,
and a test reads that list to be sure a file backend has not crept back in.

The encrypted file is opt-in for a reason worth stating: its passphrase is
typed into this application rather than held by the operating system. That is
weaker than a keychain and stronger than not being remembered at all, and which
of those matters more is a judgement only the person using it can make.

## The menu

`internal/shell` builds the application menu. Items divide in two: those the
operating system owns — the clipboard, closing a window, quitting, full screen
— which Wails handles by role, and those the interface owns, which emit an
event the frontend answers in `useMenuCommands`.

Nothing in Go knows what a room is. A menu item announces that somebody asked
for something and the interface decides what that means, so the menu item and
the keyboard shortcut run the same code.

The event names are a contract across two languages. They are declared once in
Go and written to TypeScript by:

```sh
go generate ./internal/shell
```

The generated file is committed so a checkout builds without the tooling, and
`go test ./internal/shell` fails if the two sides have drifted apart.

Do not add an item that does nothing. A menu listing what an application might
one day do teaches people not to open it; items appear as the features land.

## How requests reach the server

Not over HTTP from the webview. The interface is served out of the binary, so
there is no origin to be same-origin with and no browser holding a cookie —
requests go through the generated bindings to `internal/api`, which keeps the
address and the session on the Go side.

Pictures, videos and sounds are the exception, since a page can only show them
from an address. Their address is the application's own, under
`/api/attachments/`, and `internal/api/mediahandler.go` answers it: it only reads,
and adds the session in Go. Downloads are written straight to disk by
`internal/api/save.go`.

Everything above that is shared. `app/lib/transport.ts` turns the binding into
the transport the shared `ApiClient` is built on, so every composable in the
layer calls `useApi()` and none of them knows which client it is running in.

The two adapters are held to one contract, in
`apps/web/app/lib/transport.test.ts`: each case is written once and run against
both. That is a different question from the tests in `packages/types`, which
cover the shared client given a transport that answers however they like —
this asks whether an HTTP client and a set of Wails bindings, which have
nothing in common underneath, present the same behaviour to everything above.
A case that needed different expectations per adapter would be a behaviour the
shared layer could not rely on.

Both transports are plain functions taking their dependency as an argument,
rather than importing it. The generated binding talks to a native host that
does not exist in a test process, and a transport that could only be exercised
with the application running would not be exercised.

### A server that was never there

A refusal is the server's answer and will not change; an unreachable server
might. The shared layer decides whether to retry or to keep somebody's work on
exactly that distinction, so both adapters have to express it the same way:
neither throws an `ApiError` — that means the server answered — and neither
attaches a status, which is what `readFailure` reads.

Go returns refusals as an answer with `ok` false and reports only genuine
unreachability as an error, which is why `Send` has both.

## Upgrading Wails

Three things move together, and all three must:

```sh
go get github.com/wailsapp/wails/v3@vX             # the Go side
go install github.com/wailsapp/wails/v3/cmd/wails3@vX   # the CLI
bun add --cwd frontend @wailsio/runtime@X          # the JavaScript side
```

The Go library and `@wailsio/runtime` are two halves of one bridge, released
together. When they disagree the application builds, starts, opens a window —
and the window is blank, with nothing in any log to say why. Upgrading the Go
side alone is the easy mistake, and it costs an hour to diagnose.

`internal/shell/runtime_test.go` compares the two and fails if they drift. It
also refuses a version range: `^3.0.0-beta.19` resolves to whatever npm feels
like, which is the same failure with an extra step.

## Regenerating the bindings

`wails3 generate bindings -ts -i` writes TypeScript mirroring the Go services
into `frontend/bindings`, which the frontend reaches through the `#bindings`
alias. They are not committed. `wails3 task build` and `wails3 dev` (each run
through `go run` as above) regenerate
them; anything else that compiles the frontend — `bun run typecheck` at the
root, `bun run --cwd frontend build` — needs them generated first, with the CLI
at the version in `go.mod`:

```sh
go run github.com/wailsapp/wails/v3/cmd/wails3 generate bindings -ts -i
```

## The version

`build/config.yml` carries the version shown on the About screen, and is
written from the `VERSION` file at the repository root by
`scripts/sync-version.ts`. Do not edit it by hand — two places claiming a
version is one place being wrong.

## Cutting a release

Set `VERSION`, run `bun run version:sync`, write what is new in it (below),
commit, and push a tag that matches:

```sh
git tag v0.2.0 && git push origin v0.2.0
```

`.github/workflows/release.yml` does the rest. It refuses outright if the tag
and `VERSION` disagree — a binary that reports one version and is published as
another is worse than a release that did not happen. It refuses too if nobody
wrote what is new.

What it produces, per platform:

- the plain binary;
- what can update itself: an AppImage on Linux amd64, a zipped `.app` on macOS,
  the `.exe` on Windows;
- for distributions, a `.deb` and an `.rpm` (amd64 and arm64);
- `baraza-update-manifest.json`, listing one of those per platform, each signed;
- `baraza-whats-new.json`, the words about this version and the ones before it,
  signed with the same key;
- a sigstore bundle beside every artifact (`.sigstore.json` appended), for
  anybody checking a download by hand: it proves `release.yml` built it for
  that tag, with no key involved.

### What is new

`whats-new.json` at the repository root holds a few plain sentences for each
version, newest first, in English and Swahili, under `new`, `better` and
`fixed`. They are for the people using Baraza rather than the people building
it, and are shown as text, so Markdown and HTML have no effect. Both languages
need the same number of lines in each group, at most 12, each at most 200
characters. To check them, from the repository root:

```sh
go run ./apps/desktop/cmd/whats-new check -version 0.3.0
```

The release puts the English words on the release page, above the list of
commits, and signs the whole file as `baraza-whats-new.json`. `internal/whatsnew`
has the rules and the signature. What is signed starts with a line of its own
naming what it is, so a signature made for an update cannot pass for one made
for words, or the other way round.

### How the client updates

Wails' updater does the work. It reads `baraza-update-manifest.json` from the latest
release, downloads this platform's artifact, checks it was signed with the key
whose public half is built into the application
(`build/baraza.key.pub`), swaps it for the running copy — the AppImage, or the
`.app` bundle — restarts, and rolls back if the new version will not start.

Only a copy that can be replaced updates itself: an AppImage, a `.app`, or a
Windows executable, each somewhere it may write (`internal/updater`'s
`CanSelfUpdate`). Everything else — a `.deb` or `.rpm`, the plain binary, the
GTK3 build, Linux on arm64, which has no AppImage — is told of the update and
given the release page. The manifest has one entry per platform because Wails
takes the first that matches.

**Trying an update locally.** Build an AppImage, change the version in
`internal/buildinfo/version.go` and build another, sign a manifest for the
second with `wails3 updater manifest -key baraza.key -url-prefix
http://localhost:8491/`, serve that directory, and run the first AppImage with
`BARAZA_UPDATE_MANIFEST=http://localhost:8491/baraza-update-manifest.json`. Help → Check
for updates then finds, downloads, verifies, installs and restarts into it. The
override only changes where the manifest is read from: what it offers must
still be signed with `baraza.key`.

### The signing key

`wails3 updater genkey -out baraza.key` made it. The private half is `baraza.key`
(gitignored), kept as the `BARAZA_UPDATER_KEY` repository secret and an offline
backup; the release fails before publishing without it. Losing it strands every
installed copy, since no update can then be signed for them. To change it, ship
one release signed with the old key whose `build/baraza.key.pub` is the new one.

## Platforms

Built for Linux, macOS and Windows. Phones and tablets are the progressive
web application's job, so the mobile targets Wails scaffolds are not kept
here.

## If the window comes up blank on Linux

The window is drawn by WebKitGTK, and on NVIDIA's proprietary driver it can
come up blank — or die with "Error 71 (Protocol error)" — because that driver
fails to map the shared buffers WebKit asks for. It happens under both
Wayland and X11, so switching session type is not a cure.

Wails already handles the usual case: at startup it looks for
`/sys/module/nvidia`, and if that kernel module is loaded it turns the
DMA-BUF renderer off before WebKit starts. Nothing is required of you.

What that check misses is a card running the open-source nouveau driver,
which loads a differently named module. Whether nouveau needs the workaround
at all is unconfirmed — the underlying bug is described against the
proprietary driver. If you are on one of those cards and the window is blank,
set the switch yourself:

```sh
WEBKIT_DISABLE_DMABUF_RENDERER=1 baraza
```

It is honoured whatever the detection concluded, so it is also the way to
rule the renderer in or out when you are not sure what you are looking at.
Making it permanent means putting it in the environment the desktop entry
launches with, not in a shell profile, since nothing launched from a menu
reads those.

Both backends are otherwise equivalent, and are checked that way: the same
window rendered through Wayland and through XWayland produces the same
picture, pixel for pixel.
