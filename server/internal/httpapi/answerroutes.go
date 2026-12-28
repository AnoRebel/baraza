package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"

	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/events"
	"github.com/AnoRebel/baraza/server/internal/rooms"
)

/*
Acting on a message by naming it, which is all a notification can do: it knows
which message it is about, and nothing of the conversation around it. Where an
answer belongs is decided here, so that no two clients can disagree about it.
*/

type answerRequest struct {
	Body string `json:"body"`
	// ClientToken makes a retry safe, as it does when sending. It has no effect
	// where another server hosts the conversation.
	ClientToken string `json:"clientToken"`
}

/*
handleAnswer posts an answer to a message: in its thread if it is in one, and
through the server hosting the conversation if that is another. The reader has
then read as far as the message they answered.
*/
func (s *Server) handleAnswer(c *echo.Context) error {
	user, _ := currentUser(c)

	roomID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "no such room")
	}

	var request answerRequest
	if err := c.Bind(&request); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "the request body could not be read")
	}

	// Finished even if the connection drops: posting an answer without
	// recording its token would have the retry post it again.
	ctx := context.WithoutCancel(c.Request().Context())
	c.SetRequest(c.Request().WithContext(ctx))

	/*
		A retry is answered with what was sent, before asking whether the message
		can still be answered. It may have gone since, and one that goes once it
		has been read may have gone because of the answer.
	*/
	sent, err := s.alreadySent(ctx, roomID, user.ID, request.ClientToken)
	if err != nil {
		return err
	}
	if sent != nil {
		return c.JSON(http.StatusCreated, s.withAttachments(ctx, messageResponseOf(*sent), *sent))
	}

	room, message, err := s.messageShownTo(c, roomID, user.ID, c.Param("eventId"))
	if err != nil {
		return roomError(err)
	}
	if !s.rooms.HostedHere(room) {
		return s.postToRemoteRoom(c, roomID, user, request.Body, nil, &message)
	}

	threadRoot := ""
	if message.ThreadRootID != nil {
		threadRoot = *message.ThreadRootID
	}
	return s.postMessage(c, roomID, user,
		sendMessageRequest{Body: request.Body, ClientToken: request.ClientToken}, threadRoot, &message)
}

/*
handleSeen marks what is up to a message as read, in its thread if it is in one.
It is not recorded as shown: the message was in a notification, not on a screen,
which is what one that goes after being seen waits for.
*/
func (s *Server) handleSeen(c *echo.Context) error {
	user, _ := currentUser(c)

	roomID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "no such room")
	}
	_, message, err := s.messageShownTo(c, roomID, user.ID, c.Param("eventId"))
	if err != nil {
		return roomError(err)
	}
	if err := s.markReadUpTo(c.Request().Context(), user.ID, message); err != nil {
		return roomError(err)
	}
	return c.NoContent(http.StatusNoContent)
}

/*
markReadUpTo moves a member's mark to a message, the thread's if it is a reply
and otherwise the conversation's, and withdraws their notifications as far. Never
backwards.
*/
func (s *Server) markReadUpTo(ctx context.Context, userID uuid.UUID, message dbgen.Event) error {
	if message.ThreadRootID != nil {
		if _, err := s.rooms.MarkThreadRead(ctx, message.RoomID, userID, message.ID, message.Sequence); err != nil {
			return err
		}
	} else {
		if _, err := s.rooms.RequireMembership(ctx, message.RoomID, userID); err != nil {
			return err
		}
		if err := s.rooms.MarkRead(ctx, message.RoomID, userID, message.Sequence); err != nil {
			return err
		}
	}
	if s.notify == nil {
		return nil
	}
	return s.notify.MarkReadUpTo(ctx, userID, message.ID)
}

/*
messageShownTo reads a message as the reader is shown it, with its conversation.

One that is deleted, has expired, is from somebody they have blocked, or is in a
thread such a person started is missing, exactly as one that never existed or is
in another conversation: a different refusal would say which.
*/
func (s *Server) messageShownTo(
	c *echo.Context, roomID, readerID uuid.UUID, eventID string,
) (dbgen.Room, dbgen.Event, error) {
	ctx := c.Request().Context()
	missing := func(err error) (dbgen.Room, dbgen.Event, error) { return dbgen.Room{}, dbgen.Event{}, err }

	room, err := s.rooms.Visible(ctx, roomID, readerID)
	if err != nil {
		return missing(err)
	}
	message, err := s.rooms.EventInRoom(ctx, roomID, eventID)
	if err != nil {
		return missing(err)
	}
	if message.Type != string(events.TypeMessageSent) || message.RedactedAt != nil {
		return missing(rooms.ErrRoomNotFound)
	}

	// Asked of the clock as well as of the content, which stays until the next
	// pass over what has expired.
	if s.moderation != nil {
		lifetimes, err := s.moderation.LifetimesFor(ctx, []string{message.ID})
		if err != nil {
			return missing(err)
		}
		if ends := lifetimes[message.ID].ExpiresAt; !ends.IsZero() && !ends.After(time.Now()) {
			return missing(rooms.ErrRoomNotFound)
		}
	}

	if s.hideFrom(c, room) {
		authors := []*uuid.UUID{message.SenderID}
		if message.ThreadRootID != nil {
			root, err := s.rooms.EventInRoom(ctx, roomID, *message.ThreadRootID)
			if err != nil {
				return missing(err)
			}
			authors = append(authors, root.SenderID)
		}
		for _, author := range authors {
			if author == nil {
				continue
			}
			blocked, err := s.queries.HasBlocked(ctx, dbgen.HasBlockedParams{BlockerID: readerID, BlockedID: *author})
			if err != nil {
				return missing(fmt.Errorf("check block: %w", err))
			}
			if blocked {
				return missing(rooms.ErrRoomNotFound)
			}
		}
	}
	return room, message, nil
}

// alreadySent is the message somebody has sent into a conversation with a
// token, or nil if there is none.
func (s *Server) alreadySent(ctx context.Context, roomID, senderID uuid.UUID, clientToken string) (*dbgen.Event, error) {
	if clientToken == "" {
		return nil, nil
	}
	id, err := s.queries.FindIdempotentSubmission(ctx, dbgen.FindIdempotentSubmissionParams{
		SenderID: senderID, ClientToken: clientToken,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("check submission: %w", err)
	}
	sent, err := s.rooms.EventInRoom(ctx, roomID, id)
	if errors.Is(err, rooms.ErrRoomNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &sent, nil
}
