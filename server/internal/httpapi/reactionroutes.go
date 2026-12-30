package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"uuid"

	"github.com/labstack/echo/v5"

	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/notify"
	"github.com/AnoRebel/baraza/server/internal/rooms"
)

// reactionResponse is one emoji on one message.
type reactionResponse struct {
	Emoji string `json:"emoji"`
	Count int    `json:"count"`
	// Users are the addresses of everybody who reacted, so a client can show
	// who without a second request.
	Users []string `json:"users"`
	// Mine lets the button show that it is already pressed.
	Mine bool `json:"mine"`
}

type reactionRequest struct {
	forAccount
	Emoji string `json:"emoji"`
}

func (s *Server) handleReact(c *echo.Context) error {
	user, _ := currentUser(c)

	roomID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "no such room")
	}

	var request reactionRequest
	if err := c.Bind(&request); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "the request body could not be read")
	}
	if err := request.refuse(user); err != nil {
		return err
	}

	ctx := c.Request().Context()
	eventID := c.Param("eventId")

	err = s.rooms.React(ctx, roomID, user.ID, eventID, request.Emoji)
	if errors.Is(err, rooms.ErrNotAnEmoji) {
		return echo.NewHTTPError(http.StatusBadRequest, "a reaction must be a single emoji")
	}
	if err != nil {
		return roomError(err)
	}

	// Whoever wrote it hears about it. The emoji travels with the
	// notification, so taking the reaction back later does not leave a
	// notification that cannot explain itself.
	if s.notify != nil {
		if event, err := s.rooms.EventInRoom(ctx, roomID, eventID); err == nil && event.SenderID != nil {
			s.notify.About(ctx, *event.SenderID, user.ID,
				s.rooms.UserAddress(user.Username), roomID, eventID,
				notify.ReasonReaction, request.Emoji)
		}
	}

	return c.NoContent(http.StatusNoContent)
}

func (s *Server) handleUnreact(c *echo.Context) error {
	user, _ := currentUser(c)

	roomID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "no such room")
	}

	// The emoji is in the query rather than the body: this is a DELETE, and a
	// body on one is widely ignored by proxies and client libraries.
	emoji := c.QueryParam("emoji")
	if emoji == "" {
		return echo.NewHTTPError(http.StatusBadRequest, "which reaction to remove")
	}

	if err := s.rooms.Unreact(
		c.Request().Context(), roomID, user.ID, c.Param("eventId"), emoji,
	); err != nil {
		return roomError(err)
	}

	return c.NoContent(http.StatusNoContent)
}

// maxReactionEvents is how many messages one request may name.
const maxReactionEvents = 100

/*
handleRoomReactions returns every reaction in a room's timeline at once.

Per room rather than per message, for the same reason thread counts are: a
timeline draws every message it has, and a request each would be one request
per message.
*/
func (s *Server) handleRoomReactions(c *echo.Context) error {
	user, _ := currentUser(c)
	ctx := c.Request().Context()

	roomID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "no such room")
	}

	room, err := s.rooms.Visible(ctx, roomID, user.ID)
	if err != nil {
		return roomError(err)
	}

	// Named messages, when asked: a reader paging through a channel has the
	// ones on screen, not the whole timeline.
	var events []dbgen.Event
	if named := c.QueryParams()["event"]; len(named) > 0 {
		if len(named) > maxReactionEvents {
			return echo.NewHTTPError(http.StatusBadRequest, "ask about at most "+strconv.Itoa(maxReactionEvents)+" messages at once")
		}
		events = make([]dbgen.Event, len(named))
		for i, id := range named {
			events[i].ID = id
		}
	} else if thread := c.QueryParam("thread"); thread != "" {
		root, replies, err := s.rooms.Thread(ctx, roomID, user.ID, thread, s.hideFrom(c, room))
		if err != nil {
			return roomError(err)
		}
		events = append([]dbgen.Event{root}, replies...)
	} else {
		events, err = s.rooms.Timeline(ctx, roomID, user.ID, 0, s.hideFrom(c, room))
		if err != nil {
			return roomError(err)
		}
	}

	ids := make([]string, 0, len(events))
	for _, event := range events {
		ids = append(ids, event.ID)
	}

	byEvent, err := s.rooms.ReactionsFor(ctx, roomID, ids, user.ID)
	if err != nil {
		return err
	}

	response := make(map[string][]reactionResponse, len(byEvent))
	for eventID, reactions := range byEvent {
		rendered := make([]reactionResponse, 0, len(reactions))
		for _, reaction := range reactions {
			rendered = append(rendered, reactionResponse{
				Emoji: reaction.Emoji,
				Count: len(reaction.Users),
				Users: reaction.Users,
				Mine:  reaction.Mine,
			})
		}
		response[eventID] = rendered
	}

	return c.JSON(http.StatusOK, response)
}
