package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"uuid"

	"github.com/labstack/echo/v5"

	"github.com/AnoRebel/baraza/server/internal/authz"
	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
)

/*
mayPost reports why somebody cannot post in a channel, or nil.

Two separate rules that both stop a message. A ban keeps somebody out of the
channel entirely; a restriction leaves them in it, reading, and silenced. The
distinction matters to the person: one says leave, the other says wait.

Both are told plainly. Unlike a blocked direct message, where the refusal must
not disclose why, somebody restricted in a channel needs to know they are —
otherwise they will simply keep trying, and a moderator's decision that nobody
understands changes no behaviour.
*/
func (s *Server) mayPost(ctx context.Context, roomID, userID uuid.UUID) error {
	if s.moderation == nil {
		return nil
	}

	if s.moderation.IsBanned(ctx, roomID, userID) {
		return echo.NewHTTPError(http.StatusForbidden,
			"you are banned from this channel")
	}

	if s.moderation.IsPostingRestricted(ctx, userID, roomID) {
		return echo.NewHTTPError(http.StatusForbidden,
			"you cannot post in this channel at the moment")
	}

	return nil
}

/*
requirePosting refuses a request that would put words into the channel the
route names, from somebody who may not.

channel.post and mayPost together, on every route that does it — sending,
replying, editing, scheduling — rather than in each handler. The handler that
forgets is the way round a restriction: a reply in a thread is as audible as a
message, and an edit can replace a word with a paragraph.

A message kept to be sent later may meet somebody else signed in, or its writer
banned since. The first is asked before the ban, which would be that other
person's and not its writer's. The second is still told of a message that had
arrived: it is the answer they never got, and posts nothing.
*/
func (s *Server) requirePosting() echo.MiddlewareFunc {
	permission := requireChannelPermission(authz.PermChannelPost)
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			user, signedIn := currentUser(c)
			var message postedMessage
			if signedIn {
				var err error
				if message, err = peekPosted(c); err != nil {
					return err
				}
				if err := message.refuse(user); err != nil {
					return err
				}
			}

			return permission(func(c *echo.Context) error {
				ctx := c.Request().Context()
				roomID, err := uuid.Parse(c.Param("id"))
				if err != nil {
					return next(c)
				}
				if refused := s.mayPost(ctx, roomID, user.ID); refused != nil {
					sent, err := s.rooms.Submitted(ctx, roomID, user.ID, message.ClientToken)
					if err != nil || sent == nil {
						return refused
					}
					return c.JSON(http.StatusCreated, s.withAttachments(ctx, messageResponseOf(*sent), *sent))
				}
				return next(c)
			})(c)
		}
	}
}

// requireSameAccount refuses what was meant for another account than the one
// signed in, before anything is asked about the one signed in.
func requireSameAccount(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		user, _ := currentUser(c)
		message, err := peekPosted(c)
		if err != nil {
			return err
		}
		if err := message.refuse(user); err != nil {
			return err
		}
		return next(c)
	}
}

// postedMessage is what requirePosting has to know of what is posted.
type postedMessage struct {
	forAccount
	ClientToken string `json:"clientToken"`
}

// mostPosted is far above the longest message with everything on it.
const mostPosted = 1 << 20

// peekPosted reads it from the request, and leaves the request to be read again.
func peekPosted(c *echo.Context) (postedMessage, error) {
	var message postedMessage
	request := c.Request()
	body, err := io.ReadAll(http.MaxBytesReader(c.Response(), request.Body, mostPosted))
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		return message, echo.NewHTTPError(http.StatusRequestEntityTooLarge, "the message is too long")
	}
	if err != nil {
		return message, echo.NewHTTPError(http.StatusBadRequest, "the request body could not be read")
	}
	request.Body = io.NopCloser(bytes.NewReader(body))
	// What cannot be read is refused by the handler, in its own words.
	_ = json.Unmarshal(body, &message)
	return message, nil
}

/*
mayContactAll reports whether somebody may open a conversation with everybody
in it.

All of them, not any: a group conversation with somebody who does not accept
messages from this person is a conversation that person did not agree to be in.

A moderator is exempt. Somebody must not be able to put themselves beyond
contact by the people responsible for the server — a setting that could hide
its holder from moderation would be a setting worth abusing.
*/
func (s *Server) mayContactAll(
	c *echo.Context,
	actor dbgen.User,
	participants []uuid.UUID,
) bool {
	if currentPermissions(c).AllowsServer(authz.PermModerationReview).Allowed {
		return true
	}

	for _, participant := range participants {
		if participant == actor.ID {
			continue
		}
		if !s.moderation.MayDirectMessage(c.Request().Context(), actor.ID, participant) {
			return false
		}
	}

	return true
}
