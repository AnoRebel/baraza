## Why

The desktop app shows a notification only for conversations opened since it started, and decides by rules of its own. Somebody written to in any other conversation is told nothing.

## What Changes

- **The desktop app notifies about every conversation somebody is in**, when the server decides that they are to be told: the same decision that phones and browsers follow.
- **Quiet statuses, summaries and followed threads count on the desktop** as they do elsewhere.
- **A notification follows its message**: changed when it is edited, taken away when it is deleted, in conversations that were never opened too.
- An older app or an older baraza goes on as before.

## Capabilities

### Modified Capabilities

- `platform/notifications`: how the desktop application learns of what it shows.

## Impact

- One new private frame on the live connection, and one for changes. No migration.
- The guide's page on notifications.
