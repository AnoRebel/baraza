package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"time"
	"uuid"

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

/*
forAccount is part of a request that may be made long after what it is about: a
notification that is pressed, or a message that waited to be sent. Somebody else
may be signed in on that device by then.
*/
type forAccount struct {
	// From is the account it was for. Without it, whoever is signed in acts.
	From string `json:"from"`
}

/*
refuse is the answer when somebody else is signed in: a status nothing else here
gives, so that it can be told from every other refusal.
*/
func (f forAccount) refuse(user dbgen.User) error {
	if f.From == "" || f.From == user.ID.String() {
		return nil
	}
	return echo.NewHTTPError(http.StatusPreconditionFailed, "somebody else is signed in")
}

type answerRequest struct {
	forAccount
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
	if err := request.refuse(user); err != nil {
		return err
	}

	/*
		Finished even if the connection drops: a notification is answered and put
		away, with nobody waiting to try again. The limit is that of any work
		detached from a request, and leaves time for the one call to a slow
		hosting server, which is given up after ten seconds.
	*/
	ctx, cancel := detached(c.Request().Context(), backgroundLimit)
	defer cancel()
	c.SetRequest(c.Request().WithContext(ctx))

	/*
		A retry is answered with what was sent, before asking whether the message
		can still be answered. It may have gone since, and one that goes once
		everyone has read it may have gone because of the answer.
	*/
	sent, err := s.rooms.Submitted(ctx, roomID, user.ID, request.ClientToken)
	if err != nil {
		return roomError(err)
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

A message that goes once everyone has read it goes by this mark, as it does when
a conversation is opened, so this may let it go. It is not recorded as shown,
though: it was in a notification and not on a screen, which is what the time of
one that goes some time after being seen is counted from.
*/
func (s *Server) handleSeen(c *echo.Context) error {
	user, _ := currentUser(c)

	roomID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "no such room")
	}
	var request forAccount
	if err := c.Bind(&request); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "the request body could not be read")
	}
	if err := request.refuse(user); err != nil {
		return err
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
