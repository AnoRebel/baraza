package httpapi_test

import (
	"encoding/json"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/AnoRebel/baraza/server/internal/moderation"
)

// configureFilter sets the word list and what to do about a match.
func configureFilter(t *testing.T, handler http.Handler, token, words, action string) {
	t.Helper()

	setSetting(t, handler, token, "filter.words", words)
	setSetting(t, handler, token, "filter.action", action)
}

/*
TestFilteringIsOffUntilAnOperatorConfiguresIt is the default the requirement
names.

Off is the absence of a word list rather than a separate switch, so there is
one fewer thing to set and one fewer thing to forget.
*/
func TestFilteringIsOffUntilAnOperatorConfiguresIt(t *testing.T) {
	handler := newTestAPI(t)

	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "general", "public")

	// Nothing configured. Anything goes through.
	sent := call(t, handler, http.MethodPost, "/api/rooms/"+roomID+"/messages",
		map[string]any{"body": "matusi na matusi tena"}, owner)
	if sent.Code != http.StatusCreated {
		t.Errorf("a message was filtered with no filter configured: %d", sent.Code)
	}

	if open := openReportCount(t, handler, owner); open != 0 {
		t.Errorf("%d reports were raised with no filter configured", open)
	}
}

/*
TestABlockingFilterRefusesTheMessage covers the first of the three actions.

The refusal says a content policy refused it and nothing more. Naming the word
would turn the endpoint into an oracle: one message per candidate word, and the
refusals give back the operator's whole list.
*/
func TestABlockingFilterRefusesTheMessage(t *testing.T) {
	handler := newTestAPI(t)

	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "general", "public")

	configureFilter(t, handler, owner, "matusi", "block")

	recorder := call(t, handler, http.MethodPost, "/api/rooms/"+roomID+"/messages",
		map[string]any{"body": "hii ni matusi"}, owner)

	if recorder.Code == http.StatusCreated {
		t.Fatal("a blocking filter accepted a matching message")
	}

	body := recorder.Body.String()
	if !strings.Contains(strings.ToLower(body), "content policy") {
		t.Errorf("the refusal does not say why: %s", truncate(body))
	}
	if strings.Contains(body, "matusi") {
		t.Errorf("the refusal named the word that matched, which lets the "+
			"list be recovered one message at a time: %s", truncate(body))
	}

	// And nothing was stored.
	timeline := decodeTimeline(t, call(t, handler, http.MethodGet,
		"/api/rooms/"+roomID+"/timeline?limit=50", nil, owner))
	for _, event := range timeline {
		if strings.Contains(bodyOfEvent(event), "matusi") {
			t.Error("a blocked message was stored anyway")
		}
	}
}

/*
TestAMaskingFilterDeliversWithTheWordsReplaced covers the second action.

Masked before storing rather than after. A message stored and then edited would
have existed unmasked, and anything watching the timeline live would have seen
it.
*/
func TestAMaskingFilterDeliversWithTheWordsReplaced(t *testing.T) {
	handler := newTestAPI(t)

	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "general", "public")

	configureFilter(t, handler, owner, "matusi", "mask")

	recorder := call(t, handler, http.MethodPost, "/api/rooms/"+roomID+"/messages",
		map[string]any{"body": "hii ni matusi kabisa"}, owner)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("a masking filter refused the message: %d: %s",
			recorder.Code, truncate(recorder.Body.String()))
	}

	// Stored masked, not merely displayed masked.
	timeline := decodeTimeline(t, call(t, handler, http.MethodGet,
		"/api/rooms/"+roomID+"/timeline?limit=50", nil, owner))

	found := false
	for _, event := range timeline {
		body := bodyOfEvent(event)
		if strings.Contains(body, "hii ni") {
			found = true
			if strings.Contains(body, "matusi") {
				t.Errorf("the word survived masking: %q", body)
			}
			if !strings.Contains(body, "******") {
				t.Errorf("nothing was masked: %q", body)
			}
			// The rest of the sentence survives, or masking would be
			// indistinguishable from corruption.
			if !strings.Contains(body, "kabisa") {
				t.Errorf("masking removed more than the matched word: %q", body)
			}
		}
	}
	if !found {
		t.Error("the masked message was not delivered at all")
	}
}

/*
TestAFlaggingFilterDeliversAndQueuesForReview covers the third action, and the
scenario that says a flagged message reaches the moderation queue.
*/
func TestAFlaggingFilterDeliversAndQueuesForReview(t *testing.T) {
	handler := newTestAPI(t)

	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "general", "public")

	configureFilter(t, handler, owner, "matusi", "flag")

	recorder := call(t, handler, http.MethodPost, "/api/rooms/"+roomID+"/messages",
		map[string]any{"body": "hii ni matusi"}, owner)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("a flagging filter refused the message: %d", recorder.Code)
	}

	// Delivered unaltered: flagging does not change what was said.
	timeline := decodeTimeline(t, call(t, handler, http.MethodGet,
		"/api/rooms/"+roomID+"/timeline?limit=50", nil, owner))
	delivered := false
	for _, event := range timeline {
		if strings.Contains(bodyOfEvent(event), "hii ni matusi") {
			delivered = true
		}
	}
	if !delivered {
		t.Error("a flagged message was altered or not delivered")
	}

	// And a moderator sees it.
	reports := decodeReports(t, call(t, handler, http.MethodGet, "/api/reports", nil, owner))
	if len(reports) != 1 {
		t.Fatalf("expected one report in the queue, got %d", len(reports))
	}

	report := reports[0]
	if !strings.Contains(report.ReportedBody, "matusi") {
		t.Errorf("the queued report does not carry what was said: %+v", report)
	}
	if report.Reporter == "" {
		t.Error("the report has no reporter label, so a moderator cannot tell " +
			"an automatic flag from somebody's own report")
	}
}

/*
TestEditingCannotWalkAroundTheFilter is the bypass a filter on the send path
alone would leave.

Send something harmless, then edit it into anything. A filter that stopped at
sending would be one sentence away from useless.
*/
func TestEditingCannotWalkAroundTheFilter(t *testing.T) {
	handler := newTestAPI(t)

	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "general", "public")

	configureFilter(t, handler, owner, "matusi", "block")

	eventID := sendMessage(t, handler, owner, roomID, "habari za asubuhi")

	edited := call(t, handler, http.MethodPatch,
		"/api/rooms/"+roomID+"/messages/"+eventID,
		map[string]any{"body": "sasa ni matusi"}, owner)

	if edited.Code == http.StatusCreated || edited.Code == http.StatusOK {
		t.Error("an edit walked around the content filter")
	}
}

/*
TestAnEditIsMaskedNotMerelyChecked covers what blocking alone cannot show.

Under a blocking filter the edit is refused before the stored text is ever
chosen, so a handler that checked the message and then stored the unfiltered
one would still pass. Masking is where the difference is visible: the check
must decide what is written, not merely whether to proceed.
*/
func TestAnEditIsMaskedNotMerelyChecked(t *testing.T) {
	handler := newTestAPI(t)

	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "general", "public")

	eventID := sendMessage(t, handler, owner, roomID, "habari za asubuhi")

	configureFilter(t, handler, owner, "matusi", "mask")

	edited := call(t, handler, http.MethodPatch,
		"/api/rooms/"+roomID+"/messages/"+eventID,
		map[string]any{"body": "sasa ni matusi kabisa"}, owner)
	if edited.Code != http.StatusCreated && edited.Code != http.StatusOK {
		t.Fatalf("the edit was refused: %d: %s",
			edited.Code, truncate(edited.Body.String()))
	}

	if strings.Contains(edited.Body.String(), "matusi") {
		t.Errorf("the edit was stored unmasked: %s", truncate(edited.Body.String()))
	}

	// And in the timeline, which is what other people read.
	timeline := decodeTimeline(t, call(t, handler, http.MethodGet,
		"/api/rooms/"+roomID+"/timeline?limit=50", nil, owner))
	for _, event := range timeline {
		if strings.Contains(bodyOfEvent(event), "matusi") {
			t.Errorf("an unmasked edit reached the timeline: %q", bodyOfEvent(event))
		}
	}
}

// TestThreadRepliesAreFilteredToo covers the other place a message can be
// written, which a filter on the top level alone would miss.
func TestThreadRepliesAreFilteredToo(t *testing.T) {
	handler := newTestAPI(t)

	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "general", "public")

	root := sendMessage(t, handler, owner, roomID, "swali langu")

	configureFilter(t, handler, owner, "matusi", "block")

	reply := call(t, handler, http.MethodPost,
		"/api/rooms/"+roomID+"/threads/"+root+"/replies",
		map[string]any{"body": "jibu lenye matusi"}, owner)

	if reply.Code == http.StatusCreated || reply.Code == http.StatusOK {
		t.Error("a thread reply walked around the content filter")
	}
}

/*
TestScheduledMessagesAreFilteredWhenScheduled covers the path with nobody
present at delivery.

Blocking has to refuse while the author is here to be told. A message accepted
now and dropped in an hour is a message its author believes was sent.
*/
func TestScheduledMessagesAreFilteredWhenScheduled(t *testing.T) {
	handler := newTestAPI(t)

	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "general", "public")

	configureFilter(t, handler, owner, "matusi", "block")

	recorder := call(t, handler, http.MethodPost, "/api/rooms/"+roomID+"/scheduled",
		map[string]any{"body": "matusi baadaye", "sendAt": whenSoon()}, owner)

	if recorder.Code == http.StatusCreated || recorder.Code == http.StatusOK {
		t.Error("a scheduled message walked around the content filter")
	}
}

/*
TestACommentOnAForwardedMessageIsFiltered covers what somebody writes beside a
message they pass on, under each of the three actions.
*/
func TestACommentOnAForwardedMessageIsFiltered(t *testing.T) {
	for action, want := range map[string]struct {
		code    int
		comment string
		reports int
	}{
		"block": {http.StatusUnprocessableEntity, "", 0},
		"mask":  {http.StatusCreated, "hii ni ****** kabisa", 1},
		"flag":  {http.StatusCreated, "hii ni matusi kabisa", 1},
	} {
		t.Run(action, func(t *testing.T) {
			handler := newTestAPI(t)
			owner := completeSetup(t, handler)
			source := makeRoom(t, handler, owner, "source", "public")
			destination := makeRoom(t, handler, owner, "destination", "public")
			eventID := sendMessage(t, handler, owner, source, "habari za asubuhi")
			configureFilter(t, handler, owner, "matusi", action)

			forwarded := call(t, handler, http.MethodPost,
				"/api/rooms/"+source+"/messages/"+eventID+"/forward",
				map[string]any{"to": destination, "comment": "hii ni matusi kabisa"}, owner)
			if forwarded.Code != want.code {
				t.Fatalf("forwarding returned %d, want %d: %s",
					forwarded.Code, want.code, truncate(forwarded.Body.String()))
			}

			// What was stored, which is what other people read.
			timeline := call(t, handler, http.MethodGet,
				"/api/rooms/"+destination+"/timeline?limit=50", nil, owner).Body.String()
			if arrived := strings.Contains(timeline, "forwardedFrom"); arrived != (want.comment != "") {
				t.Errorf("the message arrived: %t, for %q", arrived, action)
			}
			if !strings.Contains(timeline, want.comment) {
				t.Errorf("the comment is not %q: %s", want.comment, truncate(timeline))
			}
			if action != "flag" && strings.Contains(timeline, "matusi") {
				t.Errorf("the word was stored: %s", truncate(timeline))
			}
			if open := openReportCount(t, handler, owner); open != want.reports {
				t.Errorf("%d reports are open, want %d", open, want.reports)
			}
		})
	}
}

// A forward sent again is the one already made, whatever the filter says by then.
func TestAForwardSentAgainIsNotReportedAgain(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	source := makeRoom(t, handler, owner, "source", "public")
	destination := makeRoom(t, handler, owner, "destination", "public")
	eventID := sendMessage(t, handler, owner, source, "habari za asubuhi")
	forward := func() any {
		t.Helper()
		return decode(t, mustCall(t, handler, http.MethodPost,
			"/api/rooms/"+source+"/messages/"+eventID+"/forward",
			map[string]any{"to": destination, "comment": "hii ni matusi", "clientToken": "one"},
			owner, http.StatusCreated))["id"]
	}

	configureFilter(t, handler, owner, "matusi", "flag")
	first := forward()
	if again := forward(); again != first {
		t.Errorf("sent again it is %v, want %v", again, first)
	}
	if open := openReportCount(t, handler, owner); open != 1 {
		t.Errorf("%d reports are open, want 1", open)
	}
	configureFilter(t, handler, owner, "matusi", "block")
	if again := forward(); again != first {
		t.Errorf("sent again once the word is refused it is %v, want %v", again, first)
	}
}

// captioned uploads a picture and says something about it.
func captioned(t *testing.T, handler http.Handler, token, roomID, caption string) string {
	t.Helper()
	id := uploadedID(t, handler, token, roomID, "beach.png")
	mustCall(t, handler, http.MethodPut, "/api/attachments/"+id+"/caption",
		map[string]any{"caption": caption}, token, http.StatusNoContent)
	return id
}

// captionsKept is a file's caption everywhere one is kept: in the message that
// carries it, and on the file itself, which is what the lists of files read.
func captionsKept(t *testing.T, fileID string) (inMessage, onFile string) {
	t.Helper()
	if err := poolForTest.QueryRow(t.Context(), `
		SELECT COALESCE(file->>'caption', ''), a.caption
		FROM attachments a JOIN events e ON e.id = a.event_id,
		     jsonb_array_elements(e.content->'attachments') file
		WHERE a.id = $1 AND file->>'id' = a.id::text`, fileID).Scan(&inMessage, &onFile); err != nil {
		t.Fatalf("reading what is kept of a file: %v", err)
	}
	return inMessage, onFile
}

// filterReport is the one report waiting: what matched, and what was said.
func filterReport(t *testing.T, handler http.Handler, token string) (detail, said string) {
	t.Helper()
	serverOf(handler).WaitForBackground()
	reports := decodeList(t, call(t, handler, http.MethodGet, "/api/reports", nil, token))
	if len(reports) != 1 {
		t.Fatalf("%d reports are open, want 1: %v", len(reports), reports)
	}
	report, _ := reports[0].(map[string]any)
	detail, _ = report["detail"].(string)
	said, _ = report["reportedBody"].(string)
	return detail, said
}

/*
TestCaptionsAreFiltered covers what is said about a file, under each of the
three actions and wherever a message with files is sent.
*/
func TestCaptionsAreFiltered(t *testing.T) {
	for action, caption := range map[string]string{
		"block": "",
		"mask":  "picha ya ******",
		"flag":  "picha ya matusi",
	} {
		for _, where := range []string{"messages", "replies"} {
			t.Run(action+" in "+where, func(t *testing.T) {
				handler := newTestAPI(t)
				owner := completeSetup(t, handler)
				roomID := makeRoom(t, handler, owner, "general", "public")
				path := "/api/rooms/" + roomID + "/messages"
				if where == "replies" {
					path = "/api/rooms/" + roomID + "/threads/" +
						sendMessage(t, handler, owner, roomID, "swali langu") + "/replies"
				}
				innocent := captioned(t, handler, owner, roomID, "bahari")
				file := captioned(t, handler, owner, roomID, "picha ya matusi")
				configureFilter(t, handler, owner, "matusi, tusi", action)
				before := countOf(t, "SELECT count(*) FROM events WHERE room_id = $1", roomID)

				words := "hili ni tusi"
				if action == "block" {
					words = "habari"
				}
				sent := call(t, handler, http.MethodPost, path, map[string]any{
					"body": words, "attachmentIds": []string{innocent, file},
				}, owner)

				if action == "block" {
					if sent.Code != http.StatusUnprocessableEntity {
						t.Fatalf("sending returned %d, want 422: %s", sent.Code, truncate(sent.Body.String()))
					}
					if now := countOf(t, "SELECT count(*) FROM events WHERE room_id = $1", roomID); now != before {
						t.Error("a refused message was stored")
					}
					if open := openReportCount(t, handler, owner); open != 0 {
						t.Errorf("%d reports are open for a refused message", open)
					}
					// Its caption put right, the same file can be sent.
					mustCall(t, handler, http.MethodPut, "/api/attachments/"+file+"/caption",
						map[string]any{"caption": "picha"}, owner, http.StatusNoContent)
					mustCall(t, handler, http.MethodPost, path,
						map[string]any{"attachmentIds": []string{innocent, file}}, owner, http.StatusCreated)
					return
				}

				if sent.Code != http.StatusCreated {
					t.Fatalf("sending returned %d: %s", sent.Code, truncate(sent.Body.String()))
				}
				if inMessage, onFile := captionsKept(t, file); inMessage != caption || onFile != caption {
					t.Errorf("the message keeps %q and the file %q, want %q", inMessage, onFile, caption)
				}
				if inMessage, onFile := captionsKept(t, innocent); inMessage != "bahari" || onFile != "bahari" {
					t.Errorf("an innocent caption became %q and %q", inMessage, onFile)
				}
				if action == "mask" && strings.Contains(sent.Body.String(), "matusi") {
					t.Errorf("the sender is shown the word: %s", truncate(sent.Body.String()))
				}
				listed := mustCall(t, handler, http.MethodGet, "/api/me/files", nil, owner, http.StatusOK).Body.String()
				if !strings.Contains(listed, caption) {
					t.Errorf("the list of files does not say %q: %s", caption, truncate(listed))
				}
				detail, said := filterReport(t, handler, owner)
				if !strings.HasSuffix(detail, ": tusi, matusi") {
					t.Errorf("the report says %q, want both words", detail)
				}
				if !strings.Contains(said, caption) || !strings.Contains(said, "hili ni ") {
					t.Errorf("the report carries %q, want the message and its caption", said)
				}
			})
		}
	}
}

/*
A message sent again is the one already sent, and one whose files were not put
on it the first time gets them with the captions the message has.
*/
func TestAMessageWithACaptionSentAgainIsNotReportedAgain(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "general", "public")
	file := captioned(t, handler, owner, roomID, "picha ya matusi")
	configureFilter(t, handler, owner, "matusi", "mask")
	send := func() any {
		t.Helper()
		return decode(t, mustCall(t, handler, http.MethodPost, "/api/rooms/"+roomID+"/messages",
			map[string]any{"attachmentIds": []string{file}, "clientToken": "one"}, owner, http.StatusCreated))["id"]
	}

	first := send()
	filterReport(t, handler, owner)
	// As it was left by a server that stopped before putting the file on it.
	if _, err := poolForTest.Exec(t.Context(),
		"UPDATE attachments SET event_id = NULL, caption = 'picha ya matusi' WHERE id = $1", file); err != nil {
		t.Fatal(err)
	}
	configureFilter(t, handler, owner, "matusi", "block")
	if again := send(); again != first {
		t.Errorf("sent again it is %v, want %v", again, first)
	}
	if inMessage, onFile := captionsKept(t, file); inMessage != "picha ya ******" || onFile != inMessage {
		t.Errorf("the message keeps %q and the file %q", inMessage, onFile)
	}
	filterReport(t, handler, owner)
}

/*
TestAScheduledMessageIsReportedOnceSent: nobody but its author may know of it
before, and what they are told of is the message it became.
*/
func TestAScheduledMessageIsReportedOnceSent(t *testing.T) {
	for _, action := range []string{"mask", "flag"} {
		for _, how := range []string{"when due", "now"} {
			t.Run(action+" "+how, func(t *testing.T) {
				handler := newTestAPI(t)
				owner := completeSetup(t, handler)
				roomID := makeRoom(t, handler, owner, "general", "public")
				file := captioned(t, handler, owner, roomID, "picha ya matusi")
				configureFilter(t, handler, owner, "matusi, tusi", action)

				id, _ := decode(t, mustCall(t, handler, http.MethodPost, "/api/rooms/"+roomID+"/scheduled", map[string]any{
					"body": "hili ni tusi", "attachments": []string{file}, "sendAt": whenSoon(),
				}, owner, http.StatusCreated))["id"].(string)
				if open := openReportCount(t, handler, owner); open != 0 {
					t.Fatalf("%d reports are open before it is sent", open)
				}

				if how == "now" {
					mustCall(t, handler, http.MethodPost, "/api/me/scheduled/"+id+"/send", nil, owner, http.StatusCreated)
				} else {
					makeDue(t, scheduledDatabase(t))
					if sent := serverOf(handler).DeliverScheduled(t.Context()); sent != 1 {
						t.Fatalf("%d messages were sent, want 1", sent)
					}
				}

				want := map[string]string{"mask": "picha ya ******", "flag": "picha ya matusi"}[action]
				if inMessage, onFile := captionsKept(t, file); inMessage != want || onFile != want {
					t.Errorf("the message keeps %q and the file %q, want %q", inMessage, onFile, want)
				}
				detail, said := filterReport(t, handler, owner)
				if !strings.HasSuffix(detail, ": tusi, matusi") {
					t.Errorf("the report says %q, want both words, once", detail)
				}
				if !strings.Contains(said, want) || !strings.Contains(said, "hili ni ") {
					t.Errorf("the report carries %q", said)
				}
				if named := countOf(t, `SELECT count(*) FROM reports r JOIN scheduled_messages s ON s.sent_event_id = r.event_id
					WHERE s.id = $1 AND r.room_id = s.room_id`, id); named != 1 {
					t.Error("the report does not name the message it became")
				}
			})
		}
	}
}

// What a scheduled message is reported for is what it says when it goes.
func TestRewordingAScheduledMessageReplacesWhatMatched(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "general", "public")
	configureFilter(t, handler, owner, "matusi, tusi", "mask")
	reword := func(id string, change map[string]any) {
		t.Helper()
		mustCall(t, handler, http.MethodPatch, "/api/me/scheduled/"+id, change, owner, http.StatusOK)
	}
	send := func(id string) {
		t.Helper()
		mustCall(t, handler, http.MethodPost, "/api/me/scheduled/"+id+"/send", nil, owner, http.StatusCreated)
	}

	cleaned := schedule(t, handler, owner, roomID, "hii ni matusi")
	reword(cleaned, map[string]any{"body": "habari"})
	send(cleaned)
	if open := openReportCount(t, handler, owner); open != 0 {
		t.Errorf("%d reports are open for a message that no longer says it", open)
	}

	changed := schedule(t, handler, owner, roomID, "hii ni matusi")
	reword(changed, map[string]any{"body": "hili ni tusi"})
	// Moving it says nothing about its words.
	reword(changed, map[string]any{"sendAt": whenSoon()})
	send(changed)
	if detail, said := filterReport(t, handler, owner); !strings.HasSuffix(detail, ": tusi") || said != "hili ni ****" {
		t.Errorf("the report says %q of %q", detail, said)
	}
}

/*
A caption is refused while its author is scheduling the message. One that is
refused only by the time it goes has nobody to be told: the message goes with
the words masked, and is reported.
*/
func TestABlockedCaptionOnAScheduledMessage(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "general", "public")
	configureFilter(t, handler, owner, "matusi", "block")
	file := captioned(t, handler, owner, roomID, "picha ya matusi")
	later := map[string]any{"body": "habari", "attachments": []string{file}, "sendAt": whenSoon()}

	mustCall(t, handler, http.MethodPost, "/api/rooms/"+roomID+"/scheduled", later, owner, http.StatusUnprocessableEntity)

	mustCall(t, handler, http.MethodPut, "/api/attachments/"+file+"/caption",
		map[string]any{"caption": "picha ya tusi"}, owner, http.StatusNoContent)
	mustCall(t, handler, http.MethodPost, "/api/rooms/"+roomID+"/scheduled", later, owner, http.StatusCreated)
	configureFilter(t, handler, owner, "tusi", "block")
	makeDue(t, scheduledDatabase(t))
	if sent := serverOf(handler).DeliverScheduled(t.Context()); sent != 1 {
		t.Fatalf("%d messages were sent, want 1", sent)
	}
	if inMessage, onFile := captionsKept(t, file); inMessage != "picha ya ****" || onFile != inMessage {
		t.Errorf("the message keeps %q and the file %q", inMessage, onFile)
	}
	filterReport(t, handler, owner)
}

/*
Its author is there when a scheduled message is sent at once, so a caption
blocked by then is refused to them, and the message waits as it was. Its own
words were judged as they were written, for this as for sending it when due.
*/
func TestSendingAScheduledMessageNowRefusesABlockedCaption(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "general", "public")
	file := captioned(t, handler, owner, roomID, "picha ya matusi")
	id, _ := decode(t, mustCall(t, handler, http.MethodPost, "/api/rooms/"+roomID+"/scheduled", map[string]any{
		"body": "hili ni tusi", "attachments": []string{file}, "sendAt": whenSoon(),
	}, owner, http.StatusCreated))["id"].(string)
	waiting := func() string {
		t.Helper()
		return mustCall(t, handler, http.MethodGet, "/api/me/scheduled", nil, owner, http.StatusOK).Body.String()
	}
	before := waiting()
	events := countOf(t, "SELECT count(*) FROM events WHERE room_id = $1", roomID)

	configureFilter(t, handler, owner, "matusi, tusi", "block")
	mustCall(t, handler, http.MethodPost, "/api/me/scheduled/"+id+"/send", nil, owner, http.StatusUnprocessableEntity)
	if now := countOf(t, "SELECT count(*) FROM events WHERE room_id = $1", roomID); now != events {
		t.Error("a refused message was sent")
	}
	if after := waiting(); after != before {
		t.Errorf("what waits became %s, want %s", after, before)
	}
	if open := openReportCount(t, handler, owner); open != 0 {
		t.Errorf("%d reports are open for a message that was not sent", open)
	}

	// Moving it still works, and with its caption put right it goes.
	mustCall(t, handler, http.MethodPatch, "/api/me/scheduled/"+id, map[string]any{"sendAt": whenSoon()}, owner, http.StatusOK)
	mustCall(t, handler, http.MethodPut, "/api/attachments/"+file+"/caption",
		map[string]any{"caption": "picha"}, owner, http.StatusNoContent)
	mustCall(t, handler, http.MethodPost, "/api/me/scheduled/"+id+"/send", nil, owner, http.StatusCreated)
}

// What matched is kept only while the message waits.
func TestWhatMatchedIsForgottenOnceAScheduledMessageIsDone(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "general", "public")
	configureFilter(t, handler, owner, "matusi", "flag")
	kept := func(id string) int {
		t.Helper()
		return countOf(t, "SELECT cardinality(filter_matched) FROM scheduled_messages WHERE id = $1", id)
	}

	sent := schedule(t, handler, owner, roomID, "hii ni matusi")
	if kept(sent) != 1 {
		t.Fatal("what matched is not kept while the message waits")
	}
	mustCall(t, handler, http.MethodPost, "/api/me/scheduled/"+sent+"/send", nil, owner, http.StatusCreated)
	if kept(sent) != 0 {
		t.Error("what matched is kept once the message is sent")
	}
	filterReport(t, handler, owner)

	failed := schedule(t, handler, owner, roomID, "hii ni matusi")
	if _, err := poolForTest.Exec(t.Context(), "UPDATE rooms SET archived_at = now() WHERE id = $1", roomID); err != nil {
		t.Fatal(err)
	}
	mustCall(t, handler, http.MethodPost, "/api/me/scheduled/"+failed+"/send", nil, owner, http.StatusConflict)
	if kept(failed) != 0 {
		t.Error("what matched is kept once the message has failed")
	}
	filterReport(t, handler, owner)
}

// Its author alone sees an automatic reply as it is saved, and is told there
// when it may not be.
func TestSavingAnAutomaticReplyIsFiltered(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	configureFilter(t, handler, owner, "matusi", "block")
	for _, rule := range []map[string]any{
		{"message": "hii ni matusi"},
		{"message": "nipo likizo", "mentionMessage": "hii ni matusi"},
	} {
		mustCall(t, handler, http.MethodPost, "/api/me/automatic-replies", rule, owner, http.StatusUnprocessableEntity)
	}
	id := setAutomaticReply(t, handler, owner, map[string]any{"message": "nipo likizo"})
	mustCall(t, handler, http.MethodPut, "/api/me/automatic-replies/"+id,
		map[string]any{"message": "hii ni matusi"}, owner, http.StatusUnprocessableEntity)

	for _, action := range []string{"mask", "flag"} {
		configureFilter(t, handler, owner, "matusi", action)
		saved := decode(t, mustCall(t, handler, http.MethodPut, "/api/me/automatic-replies/"+id,
			map[string]any{"message": "hii ni matusi"}, owner, http.StatusOK))
		if saved["message"] != "hii ni matusi" {
			t.Errorf("under %s it was saved as %v", action, saved["message"])
		}
	}
	if open := openReportCount(t, handler, owner); open != 0 {
		t.Errorf("%d reports are open for what only its author has seen", open)
	}
}

// One whose words have been blocked since can be switched off, and otherwise
// changed while its words stay as they are. Switching it on is saying them.
func TestAnAutomaticReplyBlockedSinceCanBeSwitchedOff(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	words := map[string]any{"message": "hii ni matusi", "mentionMessage": "nipo likizo"}
	id := setAutomaticReply(t, handler, owner, maps.Clone(words))
	configureFilter(t, handler, owner, "matusi", "block")
	for _, step := range []struct {
		name   string
		change map[string]any
		want   int
	}{
		{"changing when it answers", map[string]any{"enabled": true, "replyToGroups": true}, http.StatusOK},
		{"changing its other words", map[string]any{"enabled": true, "mentionMessage": "narudi kesho"}, http.StatusUnprocessableEntity},
		{"switching it off", map[string]any{"enabled": false}, http.StatusOK},
		{"rewording it while it is off", map[string]any{"enabled": false, "mentionMessage": "narudi kesho"}, http.StatusOK},
		{"switching it on", map[string]any{"enabled": true, "mentionMessage": "narudi kesho"}, http.StatusUnprocessableEntity},
		{"switching it on with other words", map[string]any{"enabled": true, "message": "narudi kesho"}, http.StatusOK},
	} {
		change := maps.Clone(words)
		maps.Copy(change, step.change)
		if got := call(t, handler, http.MethodPut, "/api/me/automatic-replies/"+id, change, owner); got.Code != step.want {
			t.Errorf("%s returned %d, want %d: %s", step.name, got.Code, step.want, truncate(got.Body.String()))
		}
	}
}

// What is posted is held to the filter as it is then, in the conversation and
// in a thread, and one held back is not counted as an answer.
func TestAnAutomaticReplyIsFilteredWhenPosted(t *testing.T) {
	for _, kind := range []string{"direct", "mention"} {
		t.Run(kind, func(t *testing.T) {
			handler := newTestAPI(t)
			owner := completeSetup(t, handler)
			amina := registerAndSignIn(t, handler, "amina")
			setAutomaticReply(t, handler, amina, map[string]any{"message": "hii ni matusi"})
			roomID := ""
			if kind == "direct" {
				roomID = openDirectWith(t, handler, owner, "amina")
			} else {
				roomID = makeRoom(t, handler, owner, "general", "public")
				joinRoom(t, handler, amina, roomID)
			}
			ask := func() []timelineMessage {
				t.Helper()
				said := sendMessage(t, handler, owner, roomID, "@amina upo?")
				serverOf(handler).WaitForBackground()
				if kind == "direct" {
					return automatic(messagesIn(t, handler, owner, roomID))
				}
				return automatic(repliesTo(t, handler, owner, roomID, said))
			}

			configureFilter(t, handler, owner, "matusi", "block")
			if replies := ask(); len(replies) != 0 {
				t.Fatalf("a blocked reply was posted: %v", replies)
			}
			if open := openReportCount(t, handler, owner); open != 0 {
				t.Errorf("%d reports are open for a reply that was not posted", open)
			}

			configureFilter(t, handler, owner, "matusi", "mask")
			replies := ask()
			if len(replies) != 1 || replies[0].Content["body"] != "hii ni ******" {
				t.Fatalf("the replies are %v, want one, masked", replies)
			}
			if detail, said := filterReport(t, handler, owner); !strings.HasSuffix(detail, ": matusi") || said != "hii ni ******" {
				t.Errorf("the report says %q of %q", detail, said)
			}
			reports := decodeReports(t, call(t, handler, http.MethodGet, "/api/reports", nil, owner))
			if !strings.HasPrefix(reports[0].Subject, "amina@") {
				t.Errorf("the report is about %q, want amina", reports[0].Subject)
			}
			if found := countOf(t, "SELECT count(*) FROM message_search WHERE body LIKE '%matusi%'"); found != 0 {
				t.Error("search holds the word")
			}
		})
	}
}

// One that is held back leaves the record of who was answered, and when, alone.
func TestABlockedAutomaticReplyWritesNothing(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	amina := registerAndSignIn(t, handler, "amina")
	setAutomaticReply(t, handler, amina, map[string]any{"message": "hii ni matusi"})
	roomID := openDirectWith(t, handler, owner, "amina")
	sendMessage(t, handler, owner, roomID, "upo?")
	serverOf(handler).WaitForBackground()
	if _, err := poolForTest.Exec(t.Context(), "UPDATE automatic_reply_log SET sent_at = now() - interval '2 days'"); err != nil {
		t.Fatal(err)
	}
	configureFilter(t, handler, owner, "matusi", "block")
	sendMessage(t, handler, owner, roomID, "upo leo?")
	serverOf(handler).WaitForBackground()
	if left := countOf(t, `SELECT count(*) FROM automatic_reply_log
		WHERE room_id = $1 AND sent_at < now() - interval '1 day'`, roomID); left != 1 {
		t.Error("the record of an earlier answer was changed by one that was held back")
	}
}

/*
Two requests with one token are one message, and the server files one report for
it, though each request judged the words before either had stored them.
*/
func TestTheServerReportsAMessageOnce(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "general", "public")
	said := sendMessage(t, handler, owner, roomID, "hii ni matusi")
	service := moderation.NewService(poolForTest, slog.New(slog.DiscardHandler))
	var wait sync.WaitGroup
	for range 8 {
		wait.Go(func() {
			if _, err := service.FileAutomatically(t.Context(), moderation.Filing{
				EventID: said, Subject: "founder@baraza.test", Reason: moderation.ReasonOther,
				Detail: "matusi", ReportedBody: "hii ni matusi",
			}); err != nil {
				t.Errorf("filing: %v", err)
			}
		})
	}
	wait.Wait()
	filterReport(t, handler, owner)

	// Somebody's own report of it is another matter.
	mustCall(t, handler, http.MethodPost, "/api/reports", map[string]any{
		"room": roomID, "eventId": said, "subject": "founder@baraza.test", "reason": "other",
	}, owner, http.StatusCreated)
	if open := openReportCount(t, handler, owner); open != 2 {
		t.Errorf("%d reports are open, want the server's and a person's", open)
	}
}

// The subject of an enquiry is judged with its body, wherever it goes.
func TestTheSubjectOfAnEnquiryIsFiltered(t *testing.T) {
	for _, action := range []string{"block", "mask", "flag"} {
		t.Run(action, func(t *testing.T) {
			handler, admin := withDirectory(t)
			juma := publicDeveloper(t, handler, "juma")
			client := registerAndSignIn(t, handler, "client")
			configureFilter(t, handler, admin, "matusi, clinics", action)
			rooms := countOf(t, "SELECT count(*) FROM rooms")

			code, sent, body := sendEnquiry(t, handler, client, "juma", "matusi matupu")
			if action == "block" {
				if code != http.StatusUnprocessableEntity {
					t.Fatalf("it returned %d, want 422: %s", code, body)
				}
				if now := countOf(t, "SELECT count(*) FROM rooms"); now != rooms || len(enquiriesOf(t, handler, juma, "")) != 0 {
					t.Error("a refused enquiry left something behind")
				}
				return
			}
			if code != http.StatusCreated {
				t.Fatalf("it returned %d: %s", code, body)
			}
			want := map[string]string{"mask": "****** matupu", "flag": "matusi matupu"}[action]
			received := enquiriesOf(t, handler, juma, "")
			if len(received) != 1 || received[0]["subject"] != want || sent["subject"] != want {
				t.Errorf("the enquiry is %v, sent as %v; want the subject %q", received, sent["subject"], want)
			}
			room := decode(t, mustCall(t, handler, http.MethodGet, "/api/rooms/"+sent["roomId"].(string), nil, juma, http.StatusOK))
			if room["name"] != want {
				t.Errorf("its conversation is called %q, want %q", room["name"], want)
			}
			detail, said := filterReport(t, handler, admin)
			if !strings.HasSuffix(detail, ": matusi, clinics") || !slices.Contains(strings.Split(said, "\n"), want) {
				t.Errorf("the report says %q of %q", detail, said)
			}
		})
	}
}

// TestAnEditOfAReportedMessageIsReportedToo keeps one report from covering what
// is written into the message after it.
func TestAnEditOfAReportedMessageIsReportedToo(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "general", "public")
	configureFilter(t, handler, owner, "matusi, tusi", "flag")

	message := sendMessage(t, handler, owner, roomID, "haya ni matusi")
	if _, said := filterReport(t, handler, owner); said != "haya ni matusi" {
		t.Fatalf("the message was reported as saying %q", said)
	}

	mustCall(t, handler, http.MethodPatch, "/api/rooms/"+roomID+"/messages/"+message,
		map[string]string{"body": "hili ni tusi"}, owner, http.StatusCreated)
	serverOf(handler).WaitForBackground()

	said := map[string]int{}
	for _, entry := range decodeList(t, call(t, handler, http.MethodGet, "/api/reports", nil, owner)) {
		report, _ := entry.(map[string]any)
		body, _ := report["reportedBody"].(string)
		said[body]++
	}
	if len(said) != 2 || said["haya ni matusi"] != 1 || said["hili ni tusi"] != 1 {
		t.Errorf("the reports are about %v, want the message and its edit, once each", said)
	}
}

/*
TestAWordListDoesNotCatchWordsContainingIt is the Scunthorpe problem, checked
through the API rather than only in the filter's own tests.

A server that refuses "class" because the list contains "ass" is one operators
turn off, and then the filter protects nobody.
*/
func TestAWordListDoesNotCatchWordsContainingIt(t *testing.T) {
	handler := newTestAPI(t)

	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "general", "public")

	configureFilter(t, handler, owner, "ass", "block")

	recorder := call(t, handler, http.MethodPost, "/api/rooms/"+roomID+"/messages",
		map[string]any{"body": "the class was long and the passage longer"}, owner)

	if recorder.Code != http.StatusCreated {
		t.Errorf("an innocent message was refused: %d: %s",
			recorder.Code, truncate(recorder.Body.String()))
	}
}

// TestAnInvalidFilterActionIsRefused keeps a typo from meaning something.
func TestAnInvalidFilterActionIsRefused(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)

	recorder := call(t, handler, http.MethodPut, "/api/admin/settings/filter.action",
		map[string]any{"value": "delete"}, owner)

	if recorder.Code != http.StatusBadRequest {
		t.Errorf("an unknown filter action returned %d, expected 400", recorder.Code)
	}
}

// openReportCount reads how many reports are waiting.
func openReportCount(t *testing.T, handler http.Handler, token string) int {
	t.Helper()
	return len(decodeReports(t, call(t, handler, http.MethodGet, "/api/reports", nil, token)))
}

// decodeTimeline reads a room's events.
func decodeTimeline(t *testing.T, recorder *httptest.ResponseRecorder) []map[string]any {
	t.Helper()

	if recorder.Code != http.StatusOK {
		t.Fatalf("reading the timeline returned %d: %s",
			recorder.Code, truncate(recorder.Body.String()))
	}

	var timeline []map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &timeline); err != nil {
		t.Fatalf("decode timeline: %v", err)
	}
	return timeline
}

// bodyOfEvent reads a message's text, or empty for an event that has none.
func bodyOfEvent(event map[string]any) string {
	content, _ := event["content"].(map[string]any)
	body, _ := content["body"].(string)
	return body
}
