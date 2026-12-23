## Why

The platform was started for the Tanzania Developers Community, and its name, TDC, says so. What it has become is general: chat, projects, a directory, calls and federation that any community can run for itself. TDC is now one community using it, not the product. A name of its own lets other communities adopt it without adopting somebody else's identity, and leaves room for the product to grow, including paid offerings later.

The new name is **Baraza**: the bench outside a house where neighbours meet, and by extension a council. Each server is a baraza; federation is barazas talking to each other; "uko baraza gani?" is how one person asks another which server they are on.

## What Changes

- **The product is called Baraza** everywhere it names itself: interface, documentation, README, desktop app, binaries, packages and the Go module.
- **"Baraza" is the product's word for a server, in every language.** The English interface says *baraza* / *barazas* where it now says *server* for the place a community runs; the Swahili interface says *baraza* / *mabaraza* where it now says *seva*. The word is explained the first time a person meets it, and searching for "server" still finds it.
- **The Swahili interface calls a channel *kijiwe*** (plural *vijiwe*), the Tanzanian word for the spot where the same people come back to talk. English keeps *channel*.
- **"Room" leaves the interface.** It is the internal umbrella for every kind of conversation; the few messages that show it to people say *channel* (or *kijiwe*), or *conversation* where the thing may be a direct message.
- **The sign-in screen shows the server's own name and description** instead of fixed Tanzania Developers Community text, so every baraza introduces itself.
- **BREAKING: every identifier changes in one release, with no compatibility period.** Settings move from `TDC_*` to `BARAZA_*`; the session cookie, token prefixes, federation version strings and headers, webhook signature headers, desktop application ID, update feed, binaries and container image all take the new name. Existing sessions end, existing API tokens, hook addresses and call links stop working, and a server on this release cannot federate with one on an earlier release. No one outside the project runs a server or the desktop app yet, so this is the cheapest moment to do it.
- **TDC stays as the first example community** in the documentation and demos, under its own name and `tdc.or.tz`.

## Capabilities

### Modified Capabilities

Every specification that names the product, its settings, headers, prefixes or identifiers is updated to the new names. The requirements themselves do not change, apart from:

- `clients/web`: the sign-in screen introduces the server by its configured name and description.
- `federation/protocol`: version string `baraza/1`, and `Baraza-*` headers; an earlier release's `tdc/*` is not accepted.
- `integrations/webhooks`: `Baraza-*` delivery headers and signature label.

## Impact

- Everyone running the software from source: new setting names, a new local database name, a fresh sign-in.
- The hosted documentation moves to new addresses; the old ones redirect.
- The repository is already renamed on GitHub; the old address redirects there.
