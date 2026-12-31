## Why

Search should show a message as its conversation does: with the operator's filter applied, and as last edited.

## What Changes

- Search holds the words a conversation shows, and follows every edit and update of a message.
- Messages already held are brought up to date once, in the background, after a server is updated.

## Impact

Server only: `internal/search`, `internal/httpapi`, the `message_search` table (one migration). No change to the interface or its words.
