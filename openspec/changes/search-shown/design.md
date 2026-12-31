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
- Migration 000462: two triggers on `events`, which only mark or empty a row and write no words of a message; the words are always read in Go.
  - A change of a message that is stored sets the row's sequence to NULL. It covers an index that fails after an edit, and a node of an earlier release, which stores an edit without a word to search.
  - An edit or update that is emptied while its message stays (its author erased, the edit itself deleted here or by another baraza, or expired) empties the row in the same transaction and sets its sequence to NULL, if the words may be its own. The message is indexed again straight after, and the correction catches what fails. Search passes over a row without words.
  - They are a migration of their own, because no migration may hold both `message_search` and `events`: a deletion on another node holds `events` and goes on to `message_search`.
- Order of locks: **the message, then its changes, then its row in `message_search`; several messages in the order of room and place.** 000457 has it so for a deletion. Emptying a change starts from the change, so whoever does that takes the message first (`HoldMessagesOf`, `HoldPersonsMessages`, and `held` in the two statements for expiry), before the change. The trigger alone taking the message would be the other way round, and an erasure beside a deletion of the same message would deadlock. The trigger takes the message as well, which an index under way holds: the index has written its words before they are emptied, or reads the message afterwards.
- Correction: at start, in the background, rows with NULL in batches, newest first, one node at a time (advisory lock, as other start-up work does), resumed after a restart because NULL says what is left. Search goes on working meanwhile. Left out, with a line in the log, where the pool has a single connection.
- A merge of a backup brings rows back with sequence NULL, to be read again.
- Mentions and automatic replies keep working from what the sender wrote.
- Check the other ways in as well: automatic replies, enquiries, webhooks, scheduled and forwarded messages; issue and discussion search if they take filtered text.

## Tests
Masked word not found, its neighbours found; edit: new words found, old not; two edits out of order; edit to nothing; update by a program; edit from another baraza; deletion during indexing; correction of old rows, stopped halfway and resumed; two nodes; an edit emptied while its message stays, beside an index and beside a deletion of the message.

## Limits

- Until older messages have been brought up to date, search may still show their earlier words.
- The words of a message are held without their Markdown, as today.
