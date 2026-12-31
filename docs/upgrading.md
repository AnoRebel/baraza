# Upgrading a Baraza server

What happens when you move a running server from one release to another: the
ordinary case, the case where you have skipped several releases, what rolling
back does and does not do, and what to do when a migration fails partway.

This assumes the Compose deployment described in [hosting](hosting.md).
Coming from a release named TDC (0.1.0 or earlier), read
[Moving from TDC to Baraza](#moving-from-tdc-to-baraza-020) first.

## The ordinary upgrade

```sh
docker compose pull && docker compose up -d
```

That is the whole of it. There is no separate migration step, no maintenance
mode to enter, and nothing to run by hand.

The reason it can be this short is that the binary carries its own schema. The
migrations are embedded in it at build time, so a released server knows exactly
which schema it expects and never has to be pointed at a directory of files that
might not match. On start, before the connection pool opens and before it
answers anything, it compares what the database is at with what it expects and
applies whatever is missing.

Watch the log the first time:

```sh
docker compose logs -f server
```

A server with nothing to do says `database schema up to date`. One with work to
do says `applying migrations` with the versions it is moving between, then
`migrations applied`. Either way the server starts answering afterwards, and if
it does not, the log says why rather than the server silently running against a
schema it does not understand.

Some work goes on after that, while people use the server. Search holds a copy of
each message's words, and after an upgrade that changes how, the messages already
there are brought up to date in the background, newest first. A hundred thousand
take in the order of ten minutes. Until it is done, search may still show older
messages with their earlier words. A restart part way loses nothing: the next
start carries on from there. The log says `corrected what search holds` with how
many messages it went through. It needs a second database connection: with
`database.max_connections` at 1 it is left out, and the log says so once.

### Take a backup first

Every time, not only for the upgrades that look risky.

```sh
docker compose exec -T database \
  pg_dump -U baraza -d baraza --format=custom --file=/tmp/baraza.dump
docker compose cp database:/tmp/baraza.dump ./before-upgrade.dump
docker compose exec -T database rm /tmp/baraza.dump
```

Or take one from the application — Settings → More → Administration → Backups, everything — and download
it. Either works for going back; a dump is restored with Postgres's own tools,
and an archive from the application is restored by the release that made it
(an archive refuses a server at another schema version), so roll back the
release first and then restore. See [hosting](hosting.md#backup).

The reason is in the next section: a schema change is not automatically
reversible, and the dump is what makes going back possible at all. It takes
seconds on a community-sized database, and the one time it is needed it is the
only thing that helps.

### And a new one afterwards

An archive from the application can be restored only into a server at the schema
version it was made at. Once an upgrade has changed that version, the ones you
have are for going back and not for the server you now run. Take a new one from
Settings → More → Administration → Backups as soon as the upgrade is done.

## Skipping releases

**Upgrading across several releases at once is supported and needs nothing
special.** A server that has been left alone for six releases applies every
pending migration in order on its next start. There is no need to step through
the releases one at a time, and nothing is gained by doing so.

This is a property of how migrations are applied rather than a claim about any
particular pair of versions. The runner reads the schema version the database is
at, compares it with the highest version the binary carries, and applies
everything in between in sequence. Whether that gap is one migration or twenty
makes no difference to the mechanism.

Each migration runs in its own transaction wherever Postgres allows it, so a
failure part way through the sequence leaves the schema at the last version that
completed, rather than half-applied. That is what makes a long jump safe to
attempt: a failure at migration fourteen of twenty leaves a database at thirteen
and a clear message, not a database in a state nothing understands.

Every migration is also checked against a genuinely empty database in continuous
integration, applied twice to confirm the runner is idempotent. A migration
written against whatever schema its author happened to have is the classic way
an upgrade breaks for everybody else, and applying the whole sequence from empty
is the only thing that catches it.

The practical advice for a long jump is unchanged: take the backup, read the
release notes for anything between where you are and where you are going, and
watch the log on the first start.

## Rolling back

An older binary **refuses to start** against a database migrated by a newer one:

```
database schema is newer than this binary: database is at version 21, this binary expects 18
```

That refusal is the feature. Running an old build against a schema it does not
understand means operating on columns it does not know about and constraints it
does not respect, and the damage that does is quiet and cumulative. Declining is
the behaviour that makes a rollback safe to attempt at all — you find out
immediately rather than a week later.

It also means a rollback across a schema change is not a matter of pulling the
old image. Two situations, and they are very different:

**If the upgrade added no migration**, the old image starts against the current
database and there is nothing more to it. Pin the previous tag in the compose
file and bring it up.

**If the upgrade added a migration**, going back means restoring the database
from the backup taken beforehand, and then starting the old image against it.
The [restore procedure](hosting.md#restore) is the one to follow. Anything
written between the backup and the rollback is lost — that is the cost, and it
is why the backup is taken immediately before the upgrade rather than nightly.

The migrations do carry `down` files, and they are correct. But the server never
applies them: `Migrate` only ever goes up, and there is no command that steps a
schema backwards. Restoring from a dump is the supported route, and it is the
one to plan for.

## When a migration fails

A migration that fails leaves the database marked dirty, and the next start
refuses with:

```
database is marked dirty at version 14: a previous migration failed and needs manual inspection
```

The server will not continue past that, and it is right not to: applying the
next migration on top of a half-applied one is how a schema becomes something
nobody can reason about. It wants a person to look.

What to do, in order:

**Read the log from the failed run.** The error from the migration itself is
there, and it is usually specific — a constraint that existing data violates, a
column that already exists because of a previous half-run, a permission the
database user does not have.

**Restore from the backup** if you have one from immediately before, which is
the quickest route back to a known state. Then work out what happened before
trying again.

**If you do not have one**, the database is at a known version with one
migration partly applied. Inspect what that migration does — the files are in
`server/internal/db/migrations/`, and the one that failed is the version after
the number in the message. Undo its partial effects by hand, clear the dirty
flag in the `schema_migrations` table, and start again. This is genuinely manual
work and is the case the backup exists to avoid.

Either way, the cause is worth reporting. A migration that fails on a real
database and not in CI is a migration with an assumption in it about data, and
that is worth fixing for everybody rather than only working around locally.

## The web assets

One upgrade-adjacent thing that looks like a networking fault and is not.

The application shell is read once when the server starts and served from memory
on every navigation afterwards. It carries the configuration the application was
built with. So a server still running with an old shell in memory serves an
application that calls the address it was built for rather than the one it is
served from, and the browser shows requests going somewhere unexpected.

`docker compose up -d` recreates the container and therefore rereads it, so the
ordinary upgrade is unaffected. It matters when web assets are replaced
underneath a running server by any other route: reload or restart the server afterwards (Server settings, or `SIGHUP`).

## Upgrading Postgres itself

The compose file runs `postgres:18`, and a Postgres major-version upgrade is its
own operation — the data directory format changes between majors, and a new
major will not start against an old one's directory.

The compose file is already arranged to make it possible. Postgres 18 moved its
data to a version-specific directory and moved the declared volume up to
`/var/lib/postgresql`, and the file mounts that parent rather than the data path
inside it. Mounting the old path instead leaves the container writing to an
anonymous volume and failing to start, which is a confusing way to discover the
difference.

The route that always works, and the one to use unless you have a reason
otherwise:

1. Take a dump with the running major, as above.
2. Stop the stack and remove the database volume.
3. Change the image tag in `compose.yaml`.
4. Bring up only the database, and restore the dump into it.
5. Bring up the rest.

`pg_upgrade --link` is faster and the volume layout supports it, but it operates
in place and a mistake is not recoverable without the dump you would have taken
anyway. For a community-sized database the dump-and-restore takes minutes and
cannot leave you worse off.

## A checklist

For an upgrade you want to be able to walk away from:

1. Read the release notes for everything between your version and the target.
2. Back up the database, and the attachment volume if it has changed since the
   last one.
3. Note the version you are on — `curl https://your-server/api/version`.
4. `docker compose pull && docker compose up -d`.
5. Watch `docker compose logs -f server` until it reports the schema applied or
   up to date and begins serving.
6. Check `/api/health` answers 200.
7. Sign in and read a message. The health check knows the database answers; it
   does not know the application works.

## After 0.2.0

What to know about the release that follows 0.2.0:

- **The first start may take longer.** The server goes through the stored messages
  once.
- **Deleted messages are emptied more thoroughly, and for good.** The old wordings
  of messages that were edited and then deleted go, and so do the words of
  messages that were deleted on another baraza. Only a backup made before the
  upgrade still has them.
- **Blocking hides more.** Messages in channels from people somebody has blocked
  disappear for that person, including from blocks made before the upgrade.
- **On mobile data, photos wait for a press.** Each person can change this under
  **Settings → Appearance**.
- **Ask people to update the desktop application.** A message set to go a while
  after each person reads it stays longer than it should while somebody in the
  conversation still uses an older one.
- **A program that reads messages must now say which ones it showed.** If it is a
  member of a conversation and does not, a message set to go a while after each
  person reads it waits for it and does not go. How is under
  [Saying what has been read](integrating.md#saying-what-has-been-read).
- **The desktop application now remembers the barazas somebody added.** After the
  upgrade the list has those where they had ticked **Keep me signed in on this
  machine**, and they sign in once more. Any other has to be added again.
- **The desktop application asks once what closing its window should do**, even if
  this was chosen before.
- **An invitation now stops while whoever made it may not invite.** That is so
  for invitations made before the upgrade too. The list of a channel's codes says
  which ones do not work, and why.
- **A database of your own needs PostgreSQL 15 or newer.** The one in the compose
  file is 18. If its address says `sslmode=verify-ca` and names no root
  certificate, the name in the database's certificate must now match its host, or
  the server does not start. Naming the root certificate with `sslrootcert` keeps
  what `verify-ca` did before.
- **Name your reverse proxy.** The server now tells people behind a proxy apart,
  for its limits, the audit log and the list of sessions, once it trusts the proxy.
  With Docker, publish the port as `127.0.0.1:8080:8080` and set
  `BARAZA_TRUSTED_PROXIES` to `private` in your compose file; a proxy on the same
  machine as a server without Docker needs nothing. Other cases are under
  [Whose address the server sees](hosting.md#whose-address-the-server-sees).
- **Take a new application backup afterwards**, as described
  [above](#and-a-new-one-afterwards).

## Moving from TDC to Baraza (0.2.0)

Release 0.2.0 renames the software from TDC to Baraza. It was first built for
the Tanzania Developers Community, which is now one community running it, and
every name the software used for itself changes in this one release. There is
no period in which the old names still work.

The database schema contains none of those names, so the data itself carries
forward as in an ordinary upgrade. Everything around it changes.

### Settings

Every environment variable moves from the `TDC_` prefix to `BARAZA_`; the rest
of each name is unchanged. A server started with only the old names finds no
database URL and refuses to start, saying `BARAZA_DATABASE_URL` is required,
rather than starting half configured. In a `.env` file the change is one line:

```sh
sed -i 's/^TDC_/BARAZA_/' .env
```

| Before                                    | After                                           |
| ----------------------------------------- | ----------------------------------------------- |
| `TDC_SERVER_CANONICAL_ADDRESS`            | `BARAZA_SERVER_CANONICAL_ADDRESS`               |
| `TDC_SERVER_ADDRESS`                      | `BARAZA_SERVER_ADDRESS`                         |
| `TDC_SERVER_NAME`                         | `BARAZA_SERVER_NAME`                            |
| `TDC_SERVER_DESCRIPTION`                  | `BARAZA_SERVER_DESCRIPTION`                     |
| `TDC_SERVER_ALLOWED_ORIGINS`              | `BARAZA_SERVER_ALLOWED_ORIGINS`                 |
| `TDC_SERVER_SECURE_COOKIES`               | `BARAZA_SERVER_SECURE_COOKIES`                  |
| `TDC_SERVER_EXPOSE_INTERNAL_ERRORS`       | `BARAZA_SERVER_EXPOSE_INTERNAL_ERRORS`          |
| `TDC_SERVER_WEB_ROOT`                     | `BARAZA_SERVER_WEB_ROOT`                        |
| `TDC_DATABASE_URL`                        | `BARAZA_DATABASE_URL`                           |
| `TDC_DATABASE_CONNECT_TIMEOUT`            | `BARAZA_DATABASE_CONNECT_TIMEOUT`               |
| `TDC_LOG_LEVEL`, `TDC_LOG_FORMAT`         | `BARAZA_LOG_LEVEL`, `BARAZA_LOG_FORMAT`         |
| `TDC_STORAGE_BACKEND`                     | `BARAZA_STORAGE_BACKEND`                        |
| `TDC_STORAGE_DIRECTORY`                   | `BARAZA_STORAGE_DIRECTORY`                      |
| `TDC_STORAGE_S3_*`                        | `BARAZA_STORAGE_S3_*`                           |
| `TDC_ATTACHMENTS_MEDIA_SIDECAR_*`         | `BARAZA_ATTACHMENTS_MEDIA_SIDECAR_*`            |
| `TDC_ATTACHMENTS_SCANNER_*`               | `BARAZA_ATTACHMENTS_SCANNER_*`                  |
| `TDC_CALLS_TURN_SECRET`                   | `BARAZA_CALLS_TURN_SECRET`                      |
| `TDC_CALLS_TURN_REALM`                    | `BARAZA_CALLS_TURN_REALM`                       |
| `TDC_CALLS_SFU_PUBLIC_IPS`                | `BARAZA_CALLS_SFU_PUBLIC_IPS`                   |
| `TDC_CALLS_SFU_INTERFACES`                | `BARAZA_CALLS_SFU_INTERFACES`                   |
| `TDC_CALLS_SFU_UDP_PORTS`                 | `BARAZA_CALLS_SFU_UDP_PORTS`                    |
| `TDC_GIFS_PROVIDER`, `TDC_GIFS_API_KEY`   | `BARAZA_GIFS_PROVIDER`, `BARAZA_GIFS_API_KEY`   |
| `TDC_OAUTH_PROVIDERS`, `TDC_OAUTH_<ID>_*` | `BARAZA_OAUTH_PROVIDERS`, `BARAZA_OAUTH_<ID>_*` |
| `TDC_PUSH_SUBJECT`, `TDC_PUSH_VAPID_*`    | `BARAZA_PUSH_SUBJECT`, `BARAZA_PUSH_VAPID_*`    |
| `TDC_TRANSLATION_SECRET_KEY`              | `BARAZA_TRANSLATION_SECRET_KEY`                 |
| `TDC_TRANSLATION_LIBRETRANSLATE_*`        | `BARAZA_TRANSLATION_LIBRETRANSLATE_*`           |
| `TDC_TEST_*`, `TDC_DEMO_*` (development)  | `BARAZA_TEST_*`, `BARAZA_DEMO_*`                |

Any setting not listed follows the same rule. Two defaults change with the
name: `server.name` is `Baraza` rather than `TDC`, and `server.description` is
"A community on Baraza". A server that relied on them should set its own name
and description now, which is what the Tanzania Developers Community's server
does.

### What has to be issued again

Everything that carried the old name stops working, and is refused as unknown
rather than read with the prefix stripped:

- **Sessions.** The cookie is now `baraza_session`, so everybody signs in again.
- **API tokens.** Tokens beginning `tdc_` are refused. Make new ones; they
  begin `baraza_`.
- **Hook addresses.** An incoming hook's address carried a `tdc_hook_` secret.
  Make the hook again and give its new `baraza_hook_` address to whatever posts
  to it.
- **Call links.** Links beginning `tdcl_` open nothing; make new ones, which
  begin `baraza_link_`.
- **Calendar feeds.** Feed addresses beginning `tdcf_` stop answering. Subscribe
  again from the new address, which begins `baraza_feed_`.

One thing does not need reissuing. The authenticator issuer changes from TDC to
Baraza, but second-factor secrets are unchanged, so existing entries in an
authenticator app keep working under their old label; new enrolments show
Baraza.

### Integrations and federation

A program that checks headers by name needs the new names. Signed deliveries
carry `Baraza-Delivery`, `Baraza-Event` and `Baraza-Signature-HMAC` in place of
the `TDC-` ones, sign with the label `baraza` and the component
`baraza-delivery`, send `User-Agent: Baraza-Delivery/1`, and publish their keys
at `/.well-known/baraza-delivery-keys`. Responses carry `Baraza-API-Version`,
the OpenAPI document marks permissions with `x-baraza-permission`, and directory
exports are `baraza.directory.profile/1` and `baraza.directory.agreement/1`.

Federation speaks only `baraza/1`, with the `Baraza-Origin-Server` and
`Baraza-Peer-Server` headers and discovery at `/.well-known/baraza-federation`.
A server on 0.2.0 cannot federate with one still on TDC: negotiation fails with
no common version. Upgrade both sides.

### Backups, the image and the compose file

**`.tdcbackup` archives do not restore** on 0.2.0. Archives are now named
`baraza-<time>.barazabackup`. An old archive can still be opened by hand with
`age -d`, as [hosting](hosting.md#the-archive) describes, but take a `pg_dump` before
upgrading as well: that is the copy that restores on either release.

The image is `ghcr.io/anorebel/baraza/baraza-server`, the binary inside it
`baraza-server`, and the web application is served from `/usr/share/baraza/web`.
Change the image in your compose file, and `server.web_root` if you set it to
the old path.

The compose project is named `baraza`, so its volumes are `baraza_database` and
`baraza_attachments`. A stack that ran under the old file used `tdc_database`
and `tdc_attachments`, and the new one does not read them: started as it is, it
comes up empty. To keep your data, dump the database and archive the
attachments from the old stack (as in [hosting](hosting.md#backup)), bring up
the new one, and restore them into it. Remove the old volumes once you have
checked the result.

### The desktop application

The TDC desktop application, version 0.1.0, does not update to Baraza. Baraza
desktop is a different application (`net.anorebel.baraza`), and it publishes its
updates under a new name, so the old application never finds them. Uninstall
TDC, install Baraza from the
[releases page](https://github.com/AnoRebel/baraza/releases), and add your
baraza again. The old application's settings and saved sign-ins are not read.
