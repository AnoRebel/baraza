package httpapi

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"uuid"

	"github.com/labstack/echo/v5"

	"github.com/AnoRebel/baraza/server/internal/moderation"
	"github.com/AnoRebel/baraza/server/internal/rooms"
	"github.com/AnoRebel/baraza/server/internal/settings"
)

/*
Applying the operator's content filter to a message being sent.

The filter itself lives in the moderation package and knows nothing about
requests. This is where its verdict becomes an HTTP outcome, and where a
flagged message reaches the moderation queue.
*/

// filterOutcome is what the filter decided about a message.
type filterOutcome struct {
	// Body is what should actually be stored — the original, or the masked
	// version when the action is masking. The first of Texts.
	Body string
	// Texts is everything that was judged, in the order given, as it should be
	// stored.
	Texts []string
	// Blocked is set when the message is not to be stored at all. Texts are then
	// masked, for a caller with nobody left to refuse.
	Blocked bool
	// Flagged is set when a moderator should see this after it is delivered.
	Flagged bool
	// Matched are the words that hit. Shown to moderators, never to the
	// author.
	Matched []string
}

// Said is everything the message says, as it is stored, for whoever reviews it.
func (o filterOutcome) Said() string {
	return strings.Join(slices.DeleteFunc(slices.Clone(o.Texts), func(text string) bool {
		return strings.TrimSpace(text) == ""
	}), "\n")
}

/*
applyContentFilter checks a message and says what to do with it.

What is said together is judged together: a message and the captions on its
files are one refusal or one report, whichever of them matched.

Returns an error only for blocking, which is the one outcome that stops the
message. Flagging and masking both deliver, so they come back in the outcome
rather than as failures.
*/
func (s *Server) applyContentFilter(ctx context.Context, texts ...string) (filterOutcome, error) {
	outcome := s.judge(ctx, texts...)
	if outcome.Blocked {
		/*
			Deliberately vague. Naming the word that matched would turn the
			endpoint into an oracle: send a message per candidate word and read
			the refusals back to recover the operator's whole list, which is
			exactly what somebody working around a filter wants.
		*/
		return outcome, echo.NewHTTPError(http.StatusUnprocessableEntity,
			"this message was refused by this server's content policy")
	}
	return outcome, nil
}

/*
judge is applyContentFilter for something sent with nobody there to be refused.

The filter is rebuilt from the setting on each call rather than held. That is a
regexp compilation per message, which is real work — but the list is small, the
alternative is a cache that has to be invalidated from a settings write in
another process, and a filter that silently keeps applying a list an operator
deleted is worse than one that costs a millisecond.
*/
func (s *Server) judge(ctx context.Context, texts ...string) filterOutcome {
	outcome := filterOutcome{Body: texts[0], Texts: texts}

	if s.settings == nil || outcome.Said() == "" {
		return outcome
	}

	words := splitList(s.settings.Get(ctx, settings.FilterWords))
	if len(words) == 0 {
		return outcome
	}

	filter := moderation.NewFilter(words)
	masked := slices.Clone(texts)
	for i, text := range texts {
		if match, matched := filter.Check(text); matched {
			masked[i] = match.Masked
			outcome.Matched = append(outcome.Matched, match.Matched...)
		}
	}
	if len(outcome.Matched) == 0 {
		return outcome
	}
	outcome.Flagged = true

	/*
		A value the server does not recognise falls back to flagging, the
		gentlest action, rather than the harshest: a typo in a setting should not
		start refusing everybody's messages.

		Masked messages are flagged too. Somebody should see what the filter
		decided to alter, and masking silently would mean nobody ever discovers
		the list is wrong.
	*/
	action := moderation.Action(s.settings.Get(ctx, settings.FilterAction))
	if action == moderation.ActionBlock || action == moderation.ActionMask {
		outcome.Blocked = action == moderation.ActionBlock
		outcome.Texts = masked
		outcome.Body = masked[0]
	}
	return outcome
}

// captionsOf is what is said about some files, in their order.
func captionsOf(files []rooms.FileRef) []string {
	captions := make([]string, len(files))
	for i, file := range files {
		captions[i] = file.Caption
	}
	return captions
}

// setCaptions puts captions back on the files they came from.
func setCaptions(files []rooms.FileRef, captions []string) {
	for i := range files {
		files[i].Caption = captions[i]
	}
}

// splitList reads a comma-separated setting.
func splitList(value string) []string {
	parts := strings.Split(value, ",")

	items := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			items = append(items, trimmed)
		}
	}
	return items
}

/*
flagForReview puts a filtered message in the moderation queue.

Filed as a report with no reporter, which is what the reporter-non-disclosure
rule requires anyway: there is nobody to disclose. The queue a moderator reads
is the same one people's own reports arrive in, deliberately — a second queue
is a queue somebody forgets to read.

Run detached from the request. The message has already been delivered by this
point, and a moderation queue that failed to accept an entry must not turn a
successful send into an error the author sees.
*/
func (s *Server) flagForReview(
	ctx context.Context,
	roomID uuid.UUID,
	eventID string,
	author string,
	matched []string,
	body string,
) {
	// Each word once, however many parts of the message it was in.
	seen := map[string]bool{}
	once := make([]string, 0, len(matched))
	for _, word := range matched {
		if lower := strings.ToLower(word); !seen[lower] {
			seen[lower] = true
			once = append(once, word)
		}
	}
	detail := "Matched this server's content filter: " + strings.Join(once, ", ")

	s.inBackground(ctx, "flag filtered message", func(ctx context.Context) {
		if _, err := s.moderation.FileAutomatically(ctx, moderation.Filing{
			RoomID:       &roomID,
			EventID:      eventID,
			Subject:      author,
			Reason:       moderation.ReasonOther,
			Detail:       detail,
			ReportedBody: body,
		}); err != nil {
			s.log.Error("cannot flag a filtered message for review",
				"room", roomID, "event", eventID, "error", err)
		}
	})
}
