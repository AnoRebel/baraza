# Search shows what the conversation shows: plan

**Goal:** search holds and shows a message's words as its conversation does, also after an edit.

**Spec:** `openspec/changes/search-shown/design.md`

## Global Constraints

- Server only. No new words for people to read. Migration number 000461, with a working `down`.
- Mentions, automatic replies and notifications go on as they are.
- An index that fails never fails a message, an edit or the start of the server.
- The repository is public: commits, comments and docs say what search does, not what it did.

## Review Focus

- Two changes of one message indexed in the wrong order, or beside its deletion.
- A large table: the correction runs in batches, does not hold long locks, and goes on after a restart.
- Several nodes starting at once, and nodes on mixed versions writing the same table.
- A message edited to nothing, or to files only.
- Every way a message comes in: people, schedules, webhooks, programs, automatic replies, enquiries, other barazas.

### Task 1: Search holds what the conversation shows

**Files:** `server/internal/search/search.go`, `server/internal/httpapi/roomroutes.go` and the other callers of `indexForSearch`, `server/internal/db/queries/search.sql`, migration `000461_search_as_shown`, the place start-up work runs from; tests beside them; `docs/hosting.md` if it speaks of upgrades and background work.

- [ ] **Step 1: Tests, seen failing:** a masked word is not found and its neighbours are; an edit is found by its new words and not the old ones; two edits indexed in the wrong order; an edit to nothing; a program's update; an edit from another baraza; a deletion during indexing; older rows corrected, stopped halfway and gone on with; two nodes at once.
- [ ] **Step 2: Index a message by its identifier**, reading it as it stands; no caller hands over words.
- [ ] **Step 3: Index again after every edit and update.**
- [ ] **Step 4: The migration, and the correction of what is held already.**
- [ ] **Step 5: Checks, then commit.**
