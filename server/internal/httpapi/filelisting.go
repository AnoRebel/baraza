package httpapi

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"
	"uuid"

	"github.com/labstack/echo/v5"

	"github.com/AnoRebel/baraza/server/internal/attachments"
	"github.com/AnoRebel/baraza/server/internal/authz"
	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
)

// listedFileResponse is a file with what a list needs to say about it that a
// message drawing its own files does not.
type listedFileResponse struct {
	attachmentResponse
	// EventID is the message the file is on, and ThreadRoot the message whose
	// thread that is in, absent in the channel itself.
	EventID    string `json:"eventId"`
	ThreadRoot string `json:"threadRoot,omitempty"`
	Sender     string `json:"sender"`
	// SenderName is absent for somebody on another server, as on a message.
	SenderName string `json:"senderName,omitempty"`
	// CreatedAt is what the list is ordered by.
	CreatedAt time.Time `json:"createdAt"`
	// MayDelete says whether this reader may delete the file.
	MayDelete bool `json:"mayDelete"`
}

type filePageResponse struct {
	Files []listedFileResponse `json:"files"`
	// Next asks for the page after this one, and is empty on the last.
	Next string `json:"next"`
}

/*
handleRoomFiles lists the files shared in a conversation, newest first.

For members, as downloading is: being able to see that a public channel exists
is not being able to open what was shared in it.
*/
func (s *Server) handleRoomFiles(c *echo.Context) error {
	user, _ := currentUser(c)
	ctx := c.Request().Context()

	roomID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "no such room")
	}

	ask := attachments.Listing{
		RoomID: &roomID, ReaderID: user.ID, Panel: true,
		Group: attachments.Group(c.QueryParam("type")),
		After: c.QueryParam("after"),
	}
	if ask.Group != "" && !slices.Contains(attachments.Groups, ask.Group) {
		return echo.NewHTTPError(http.StatusBadRequest, "type is photos, videos, audio, documents or other")
	}
	if raw := c.QueryParam("limit"); raw != "" {
		limit, err := strconv.ParseInt(raw, 10, 32)
		if err != nil || limit < 1 || limit > attachments.MaxListed {
			return echo.NewHTTPError(http.StatusBadRequest, "limit is a number from 1 to "+strconv.Itoa(attachments.MaxListed))
		}
		ask.Limit = int32(limit)
	}

	room, err := s.rooms.RequireMembership(ctx, roomID, user.ID)
	if err != nil {
		return roomError(err)
	}
	ask.HideBlocked = s.hideFrom(c, room)

	files, next, err := s.attachments.List(ctx, ask)
	if errors.Is(err, attachments.ErrBadCursor) {
		return echo.NewHTTPError(http.StatusBadRequest, "after is the next of an earlier page")
	}
	if err != nil {
		return err
	}

	moderator := currentPermissions(c).AllowsChannel(authz.PermMessageDeleteAny, roomID).Allowed
	names := newNameBook(s.rooms)
	response := filePageResponse{Files: make([]listedFileResponse, 0, len(files)), Next: next}
	for _, file := range files {
		// The uploader is the sender: only their own files go on a message.
		listed := listedFileResponse{
			attachmentResponse: attachmentResponseOf(&file.Attachment),
			EventID:            file.EventID,
			ThreadRoot:         file.ThreadRoot,
			Sender:             file.UploaderAddress,
			CreatedAt:          file.CreatedAt.UTC(),
			MayDelete:          moderator || file.UploaderID == user.ID,
		}
		if file.UploaderID != uuid.Nil() {
			listed.SenderName = names.sender(ctx, dbgen.Event{SenderID: &file.UploaderID})
		}
		response.Files = append(response.Files, listed)
	}
	return c.JSON(http.StatusOK, response)
}
