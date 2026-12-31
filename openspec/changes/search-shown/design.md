# Search keeps what the conversation shows

Approved by Ano on 2026-12-30.

## Approaches
1. **Index reads the message as it stands (chosen).** `Index(ctx, eventID)` uses `MessageAsItStands`; no caller can hand it other words.
2. Hand `filtered.Body` in and index again at each edit route. Smaller, but every new caller can get it wrong again, and edits from other barazas come another way.
3. A trigger on `events`. The words lose their Markdown in Go (`markup.PlainText`), which SQL cannot do.

## Design
- Migration 000461: `message_search.sequence BIGINT NULL`, the place of the event whose words the row holds. NULL = from before, not checked yet. Partial index on NULL rows if the correction needs it.
- `IndexMessage` writes words and sequence, and only over a row whose sequence is NULL, lower or the same: two edits indexed in the wrong order leave the later words.
- Called after a message is stored, and after every edit and update: `publishEvent` passes each of them once, on the node that stored it, also those from another baraza (as `noticeEdited` relies on).
- Words that become empty by an edit remove the row, rather than leaving the old one as `Index` returning early does now.
- Correction: at start, in the background, rows with NULL in batches, newest first, one node at a time (advisory lock, as other start-up work does), resumed after a restart because NULL says what is left. Search goes on working meanwhile.
- Mentions and automatic replies keep working from what the sender wrote.
- Check the other ways in as well: automatic replies, enquiries, webhooks, scheduled and forwarded messages; issue and discussion search if they take filtered text.

## Tests
Masked word not found, its neighbours found; edit: new words found, old not; two edits out of order; edit to nothing; update by a program; edit from another baraza; deletion during indexing; correction of old rows, stopped halfway and resumed; two nodes.

## Limits

- Until older messages have been brought up to date, search may still show their earlier words.
- The words of a message are held without their Markdown, as today.
