package httpapi

import (
	"net/http"
	"strconv"
	"uuid"

	"github.com/labstack/echo/v5"

	"github.com/AnoRebel/baraza/server/internal/rooms"
)

type messagePageResponse struct {
	Messages []messageResponse `json:"messages"`
	Changes  []messageResponse `json:"changes"`
	HasOlder bool              `json:"hasOlder"`
	HasNewer bool              `json:"hasNewer"`
	Latest   int64             `json:"latest"`
}

/*
handleRoomMessages reads a channel a page at a time: the latest, or the one
before or after a position, or the one around a message.

Beside /timeline rather than in place of it, which answers the latest hundred
events however many of them are edits, for applications that already read that.
*/
func (s *Server) handleRoomMessages(c *echo.Context) error {
	user, _ := currentUser(c)
	ctx := c.Request().Context()

	roomID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "no such room")
	}

	var ask rooms.PageRequest
	asked := 0
	position := func(name string, raw string, into *int64) error {
		if raw == "" {
			return nil
		}
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value <= 0 {
			return echo.NewHTTPError(http.StatusBadRequest, name+" is a position in the channel, a positive number")
		}
		*into = value
		asked++
		return nil
	}
	if err := position("before", c.QueryParam("before"), &ask.Before); err != nil {
		return err
	}
	if err := position("after", c.QueryParam("after"), &ask.After); err != nil {
		return err
	}
	if ask.Around = c.QueryParam("around"); ask.Around != "" {
		asked++
	}
	if asked > 1 {
		return echo.NewHTTPError(http.StatusBadRequest, "ask for before, after or around, not more than one")
	}
	if raw := c.QueryParam("limit"); raw != "" {
		limit, err := strconv.ParseInt(raw, 10, 32)
		if err != nil || limit < 1 || limit > rooms.MaxPage {
			return echo.NewHTTPError(http.StatusBadRequest, "limit is a number from 1 to "+strconv.Itoa(rooms.MaxPage))
		}
		ask.Limit = int32(limit)
	}

	room, err := s.rooms.Visible(ctx, roomID, user.ID)
	if err != nil {
		return roomError(err)
	}
	ask.HideBlocked = s.hideFrom(c, room)
	page, err := s.rooms.Messages(ctx, roomID, user.ID, ask)
	if err != nil {
		return roomError(err)
	}

	messages, err := s.messagesFor(ctx, user.ID, page.Messages)
	if err != nil {
		return err
	}
	changes, err := s.messagesFor(ctx, user.ID, page.Changes)
	if err != nil {
		return err
	}

	return c.JSON(http.StatusOK, messagePageResponse{
		Messages: messages, Changes: changes,
		HasOlder: page.HasOlder, HasNewer: page.HasNewer, Latest: page.Latest,
	})
}
