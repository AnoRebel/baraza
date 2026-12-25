package httpapi

import (
	"context"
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
	// Copies is how many times its uploader has sent the same file, this one
	// included, whose room is only freed with the last. For whoever may delete
	// it alone: the others may be in conversations a reader is not in.
	Copies int64 `json:"copies,omitempty"`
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

	roomID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "no such room")
	}

	ask, err := askedListing(c)
	if err != nil {
		return err
	}
	ask.RoomID, ask.ReaderID, ask.Panel = &roomID, user.ID, true

	files, next, err := s.listedFiles(c, roomID, ask)
	if err != nil {
		return listingError(err)
	}
	return c.JSON(http.StatusOK, filePageResponse{Files: files, Next: next})
}

// askedListing reads what every list of files may be asked for: a type, a
// page, and how much one holds.
func askedListing(c *echo.Context) (attachments.Listing, error) {
	ask := attachments.Listing{
		Group: attachments.Group(c.QueryParam("type")),
		After: c.QueryParam("after"),
	}
	if ask.Group != "" && !slices.Contains(attachments.Groups, ask.Group) {
		return ask, echo.NewHTTPError(http.StatusBadRequest, "type is photos, videos, audio, documents or other")
	}
	if raw := c.QueryParam("limit"); raw != "" {
		limit, err := strconv.ParseInt(raw, 10, 32)
		if err != nil || limit < 1 || limit > attachments.MaxListed {
			return ask, echo.NewHTTPError(http.StatusBadRequest, "limit is a number from 1 to "+strconv.Itoa(attachments.MaxListed))
		}
		ask.Limit = int32(limit)
	}
	return ask, nil
}

// askForOrder reads the order a list may be asked for, largest first unless the
// newest is.
func askForOrder(c *echo.Context, ask *attachments.Listing) error {
	switch c.QueryParam("sort") {
	case "", "size":
		ask.BySize = true
	case "newest":
	default:
		return echo.NewHTTPError(http.StatusBadRequest, "sort is size or newest")
	}
	return nil
}

// listingError says that a page was asked for from nowhere.
func listingError(err error) error {
	if errors.Is(err, attachments.ErrBadCursor) {
		return echo.NewHTTPError(http.StatusBadRequest, "after is the next of an earlier page")
	}
	return err
}

/*
handleRoomFile answers for one file as the list would, and not at all where the
list would leave it out.

It is how somebody looking at a list from a while ago learns whether a file may
still be shown. Reading its message would say so too, and would count as having
seen that and every reply to it, some of which may go once they are seen.
*/
func (s *Server) handleRoomFile(c *echo.Context) error {
	user, _ := currentUser(c)

	roomID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "no such room")
	}
	fileID, err := uuid.Parse(c.Param("fileId"))
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "no such file")
	}

	files, _, err := s.listedFiles(c, roomID, attachments.Listing{
		RoomID: &roomID, ReaderID: user.ID, Panel: true, FileID: &fileID, Limit: 1,
	})
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return echo.NewHTTPError(http.StatusNotFound, "no such file")
	}
	return c.JSON(http.StatusOK, files[0])
}

// listedFiles reads files shared in a conversation for one of its members.
func (s *Server) listedFiles(
	c *echo.Context, roomID uuid.UUID, ask attachments.Listing,
) ([]listedFileResponse, string, error) {
	user, _ := currentUser(c)
	ctx := c.Request().Context()

	room, err := s.rooms.RequireMembership(ctx, roomID, user.ID)
	if err != nil {
		return nil, "", roomError(err)
	}
	ask.HideBlocked = s.hideFrom(c, room)

	files, next, err := s.attachments.List(ctx, ask)
	if err != nil {
		return nil, "", err
	}

	moderator := currentPermissions(c).AllowsChannel(authz.PermMessageDeleteAny, roomID).Allowed
	names := newNameBook(s.rooms)
	response := make([]listedFileResponse, 0, len(files))
	for _, file := range files {
		listed := s.listedFileResponse(ctx, names, file, moderator || file.UploaderID == user.ID)
		response = append(response, listed)
	}
	return response, next, nil
}

func (s *Server) listedFileResponse(
	ctx context.Context, names *nameBook, file attachments.Listed, mayDelete bool,
) listedFileResponse {
	// The uploader is the sender: only their own files go on a message.
	listed := listedFileResponse{
		attachmentResponse: attachmentResponseOf(&file.Attachment),
		EventID:            file.EventID,
		ThreadRoot:         file.ThreadRoot,
		Sender:             file.UploaderAddress,
		CreatedAt:          file.CreatedAt.UTC(),
		MayDelete:          mayDelete,
	}
	if mayDelete {
		listed.Copies = file.Copies
	}
	if file.UploaderID != uuid.Nil() {
		listed.SenderName = names.sender(ctx, dbgen.Event{SenderID: &file.UploaderID})
	}
	return listed
}
