package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
	"uuid"

	"github.com/labstack/echo/v5"

	"github.com/AnoRebel/baraza/server/internal/attachments"
	"github.com/AnoRebel/baraza/server/internal/audit"
	"github.com/AnoRebel/baraza/server/internal/authz"
	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/identity"
	"github.com/AnoRebel/baraza/server/internal/rooms"
	"github.com/AnoRebel/baraza/server/internal/settings"
)

const (
	// maxStorageRows is the most conversations or people one page holds, and
	// defaultStorageRows what it holds when the reader does not say.
	maxStorageRows     = 100
	defaultStorageRows = 50
	// maxRemoved is the most files one request may remove.
	maxRemoved = 100
	// maxReason is the longest reason for a removal, in characters.
	maxReason = 500
)

type storageResponse struct {
	// Used is what every file here takes, uploads in progress included, and
	// Limit what they may take, zero for no limit.
	Used  int64                `json:"used"`
	Limit int64                `json:"limit"`
	Rows  []storageRowResponse `json:"rows"`
	// More says that there are rows after these.
	More bool `json:"more"`
}

// storageRowResponse is what one conversation's files take, or one person's. A
// file is counted once in each, however often it was sent there.
type storageRowResponse struct {
	// ID is what listing its files asks for. For somebody without an account
	// here it is their address.
	ID string `json:"id"`
	// Name is absent from a direct conversation, which has People instead.
	Name   string   `json:"name,omitempty"`
	Kind   string   `json:"kind,omitempty"`
	People []string `json:"people,omitempty"`
	Bytes  int64    `json:"bytes"`
	Files  int64    `json:"files"`
}

// storedFileResponse is a file as whoever looks after the storage sees it.
type storedFileResponse struct {
	listedFileResponse
	// Hidden says that this reader may not know what the file is, and that its
	// name and everything else that would say so are left out. So is its id,
	// where they have still to see the message it disappears with.
	Hidden bool `json:"hidden,omitempty"`
	// Unsent says that it is hidden for not having been sent yet, and is left
	// out where the reader is not in the conversation, which is why already.
	Unsent       bool                 `json:"unsent,omitempty"`
	Conversation conversationResponse `json:"conversation"`
}

// conversationResponse is where a file is, which is said whether or not the
// file itself may be shown.
type conversationResponse struct {
	ID     string   `json:"id"`
	Name   string   `json:"name,omitempty"`
	Kind   string   `json:"kind"`
	People []string `json:"people,omitempty"`
	// Member says whether the reader is in it.
	Member bool `json:"member"`
	// Shared says that other servers have copies of what is sent there.
	Shared bool `json:"shared,omitempty"`
}

type storedFilesResponse struct {
	Files []storedFileResponse `json:"files"`
	// Next asks for the page after this one, and is empty on the last.
	Next string `json:"next"`
}

type removeFilesRequest struct {
	IDs    []string `json:"ids"`
	Reason string   `json:"reason"`
}

type removedFilesResponse struct {
	// FreedBytes is the room this made, which is less than the files' sizes
	// where the same file is still kept somewhere else.
	FreedBytes int64                 `json:"freedBytes"`
	Refused    []refusedFileResponse `json:"refused"`
}

// refusedFileResponse is a file that was not removed, and why.
type refusedFileResponse struct {
	ID string `json:"id"`
	// Code is file_scheduled, file_is_cover, file_gone, forbidden where this
	// person may not delete messages in its conversation, or file_failed.
	Code string `json:"code"`
}

/*
handleStorage says what the storage is used for, by conversation or by person,
largest first.

Conversations are named whether or not whoever asks is in them: they decide what
the server keeps, and could not without knowing whose it is.
*/
func (s *Server) handleStorage(c *echo.Context) error {
	ctx := c.Request().Context()

	limit, err := wholeNumber("limit", c.QueryParam("limit"), defaultStorageRows, 1, maxStorageRows)
	if err != nil {
		return err
	}
	offset, err := wholeNumber("offset", c.QueryParam("offset"), 0, 0, 1<<30)
	if err != nil {
		return err
	}

	var rows []storageRowResponse
	// One more than asked, which is how a page learns there is another.
	switch c.QueryParam("by") {
	case "", "conversation":
		rows, err = s.storageByConversation(ctx, limit+1, offset)
	case "person":
		rows, err = s.storageByPerson(ctx, limit+1, offset)
	default:
		return echo.NewHTTPError(http.StatusBadRequest, "by is conversation or person")
	}
	if err != nil {
		return err
	}
	used, err := s.storageUsed(ctx)
	if err != nil {
		return err
	}

	more := len(rows) > int(limit)
	if more {
		rows = rows[:limit]
	}
	return c.JSON(http.StatusOK, storageResponse{
		Used: used, Limit: s.limitFor(ctx, settings.MaxStorageBytes), Rows: rows, More: more,
	})
}

// wholeNumber reads a number given in a query, within bounds.
func wholeNumber(name, raw string, unset, least, most int32) (int32, error) {
	if raw == "" {
		return unset, nil
	}
	number, err := strconv.ParseInt(raw, 10, 32)
	if err != nil || number < int64(least) || number > int64(most) {
		return 0, echo.NewHTTPError(http.StatusBadRequest,
			name+" is a number from "+strconv.Itoa(int(least))+" to "+strconv.Itoa(int(most)))
	}
	return int32(number), nil
}

func (s *Server) storageByConversation(ctx context.Context, limit, offset int32) ([]storageRowResponse, error) {
	held, err := s.queries.StorageByConversation(ctx, dbgen.StorageByConversationParams{MaxRows: limit, Skip: offset})
	if err != nil {
		return nil, err
	}
	var direct []uuid.UUID
	for _, row := range held {
		if row.Kind == "direct" {
			direct = append(direct, row.ID)
		}
	}
	people, err := s.peopleIn(ctx, direct)
	if err != nil {
		return nil, err
	}

	rows := make([]storageRowResponse, 0, len(held))
	for _, row := range held {
		each := storageRowResponse{ID: row.ID.String(), Kind: row.Kind, Bytes: row.Bytes, Files: row.Files}
		if row.Kind == "direct" {
			each.People = people[row.ID]
		} else {
			each.Name = row.Name
		}
		rows = append(rows, each)
	}
	return rows, nil
}

func (s *Server) storageByPerson(ctx context.Context, limit, offset int32) ([]storageRowResponse, error) {
	held, err := s.queries.StorageByPerson(ctx, dbgen.StorageByPersonParams{MaxRows: limit, Skip: offset})
	if err != nil {
		return nil, err
	}
	rows := make([]storageRowResponse, 0, len(held))
	for _, row := range held {
		each := storageRowResponse{ID: row.Address, Name: row.Address, Bytes: row.Bytes, Files: row.Files}
		if row.UploaderID != nil {
			each.ID, each.Name = row.UploaderID.String(), identity.NameOf(row.Username, row.DisplayName)
		}
		rows = append(rows, each)
	}
	return rows, nil
}

// peopleIn is what to call everybody in each of some conversations.
func (s *Server) peopleIn(ctx context.Context, roomIDs []uuid.UUID) (map[uuid.UUID][]string, error) {
	people := map[uuid.UUID][]string{}
	if len(roomIDs) == 0 {
		return people, nil
	}
	rows, err := s.queries.ListPeopleIn(ctx, roomIDs)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		people[row.RoomID] = append(people[row.RoomID], identity.NameOf(row.Username, row.DisplayName))
	}
	return people, nil
}

/*
handleStoredFiles lists the files of one conversation or of one person, largest
first or newest first.

A file is shown to whoever could download it by being in its conversation, which
administering the server does not stand in for. It is not shown where its
message disappears once it is read, nor before somebody else has sent it. Any
file not shown is there with its size, type, date, uploader and conversation,
and nothing of what it is.

The id downloads a file for a member of its conversation, so one on a message
that disappears has none until they have seen the message, and cannot be removed
from here before.
*/
func (s *Server) handleStoredFiles(c *echo.Context) error {
	user, _ := currentUser(c)
	ctx := c.Request().Context()

	ask, err := askedListing(c)
	if err != nil {
		return err
	}
	if err := askForOrder(c, &ask); err != nil {
		return err
	}
	ask.ReaderID, ask.Stored = user.ID, true
	if err := askForScope(c, &ask); err != nil {
		return err
	}

	files, next, err := s.attachments.List(ctx, ask)
	if err != nil {
		return listingError(err)
	}

	permissions := currentPermissions(c)
	names := newNameBook(s.rooms)
	places := map[uuid.UUID]conversationResponse{}
	response := storedFilesResponse{Files: make([]storedFileResponse, 0, len(files)), Next: next}
	for _, file := range files {
		place, known := places[file.RoomID]
		if !known {
			place, err = s.conversationOf(ctx, file.RoomID, user.ID)
			if errors.Is(err, rooms.ErrRoomNotFound) {
				// Deleted since the files were read, and they with it.
				continue
			}
			if err != nil {
				return err
			}
			places[file.RoomID] = place
		}

		waiting := file.State == attachments.FileUnsent || file.State == attachments.FileScheduled
		stored := storedFileResponse{Conversation: place, Unsent: place.Member && waiting && file.UploaderID != user.ID}
		stored.Hidden = !place.Member || !tokenMayRead(c) || stored.Unsent || file.State == attachments.FileDisappearing
		unseen := place.Member && file.State == attachments.FileDisappearing && !file.Seen
		mayDelete := !unseen && !file.InUse && mayRemoveStored(permissions, file.RoomID)
		full := s.listedFileResponse(ctx, names, file, mayDelete)
		if stored.Hidden {
			stored.listedFileResponse = unnamedFileResponse(file, mayDelete)
			stored.Sender, stored.SenderName = full.Sender, full.SenderName
			if unseen {
				stored.ID = ""
			}
		} else {
			stored.listedFileResponse = full
			// The others may be in conversations this reader is not in.
			stored.Copies = 0
		}
		response.Files = append(response.Files, stored)
	}
	return c.JSON(http.StatusOK, response)
}

// askForScope reads whose files are asked for: one conversation's or one
// person's.
func askForScope(c *echo.Context, ask *attachments.Listing) error {
	conversation, person := c.QueryParam("conversation"), c.QueryParam("person")
	if (conversation == "") == (person == "") {
		return echo.NewHTTPError(http.StatusBadRequest, "ask for a conversation or for a person")
	}
	id, err := uuid.Parse(conversation + person)
	switch {
	case err == nil && person == "":
		ask.RoomID = &id
	case err == nil:
		ask.UploaderID = &id
	case strings.Contains(person, "@"):
		ask.UploaderAddress = person
	default:
		return echo.NewHTTPError(http.StatusBadRequest, "that is not the id of a conversation or a person")
	}
	return nil
}

// conversationOf is where a file is, for somebody who may not be in it.
func (s *Server) conversationOf(ctx context.Context, roomID, readerID uuid.UUID) (conversationResponse, error) {
	room, err := s.rooms.ByID(ctx, roomID)
	if err != nil {
		return conversationResponse{}, err
	}
	place := conversationResponse{
		ID: room.ID.String(), Kind: room.Kind, Shared: room.Federated || !s.rooms.HostedHere(room),
	}
	// What downloading a file from it asks.
	_, err = s.rooms.RequireMembership(ctx, roomID, readerID)
	if err != nil && !errors.Is(err, rooms.ErrNotAMember) && !errors.Is(err, rooms.ErrRoomNotFound) {
		return conversationResponse{}, err
	}
	place.Member = err == nil

	if room.Kind != "direct" {
		place.Name = room.Name
		return place, nil
	}
	people, err := s.peopleIn(ctx, []uuid.UUID{roomID})
	place.People = people[roomID]
	return place, err
}

// mayRemoveStored reports whether somebody may remove a conversation's files
// without being in it: they may delete any message on the server, and nobody
// has withdrawn that there.
func mayRemoveStored(permissions authz.Permissions, roomID uuid.UUID) bool {
	return permissions.AllowsServer(authz.PermMessageDeleteAny).Allowed &&
		permissions.AllowsChannel(authz.PermMessageDeleteAny, roomID).Allowed
}

/*
handleRemoveStoredFiles removes files from the messages they are on, which stay,
and records each with the reason.

Whoever asks need not be in their conversations, and learns nothing of what the
files were. One that cannot be removed does not keep the others, and is answered
with why.
*/
func (s *Server) handleRemoveStoredFiles(c *echo.Context) error {
	user, _ := currentUser(c)

	var request removeFilesRequest
	if err := c.Bind(&request); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "the request could not be read")
	}
	reason := strings.TrimSpace(request.Reason)
	if length := utf8.RuneCountInString(reason); length < 1 || length > maxReason {
		return echo.NewHTTPError(http.StatusBadRequest,
			"a reason of 1 to "+strconv.Itoa(maxReason)+" characters is needed")
	}
	if len(request.IDs) > maxRemoved {
		return echo.NewHTTPError(http.StatusBadRequest,
			"at most "+strconv.Itoa(maxRemoved)+" files can be removed at once")
	}

	// Finished even if whoever asked has gone, or files would be removed with
	// nobody told and nothing written in the audit log.
	ctx := context.WithoutCancel(c.Request().Context())
	c.SetRequest(c.Request().WithContext(ctx))

	response := removedFilesResponse{Refused: []refusedFileResponse{}}
	asked := map[string]bool{}
	for _, id := range request.IDs {
		if asked[id] {
			continue
		}
		asked[id] = true
		freed, refused := s.removeStoredFile(c, user, id, reason)
		response.FreedBytes += freed
		if refused != "" {
			response.Refused = append(response.Refused, refusedFileResponse{ID: id, Code: refused})
		}
	}
	return c.JSON(http.StatusOK, response)
}

// removeStoredFile removes one file and records it, or says why it did not.
func (s *Server) removeStoredFile(
	c *echo.Context, user dbgen.User, rawID, reason string,
) (freed int64, refused string) {
	ctx := c.Request().Context()
	failed := func(err error) (int64, string) {
		if errors.Is(err, attachments.ErrNotFound) {
			return 0, "file_gone"
		}
		s.log.Error("cannot remove a stored file", "attachment", rawID, "error", err)
		return 0, "file_failed"
	}

	id, err := uuid.Parse(rawID)
	if err != nil {
		return 0, "file_gone"
	}
	file, err := s.attachments.Get(ctx, id)
	if err != nil {
		return failed(err)
	}
	if !mayRemoveStored(currentPermissions(c), file.RoomID) {
		return 0, "forbidden"
	}
	if file.EventID != "" {
		if gone, err := s.messageGone(ctx, file.EventID); err != nil {
			return failed(err)
		} else if gone {
			return 0, "file_gone"
		}
	}
	held, err := s.fileHeld(ctx, file)
	if err != nil {
		return failed(err)
	}
	if held != nil {
		return 0, held.Code
	}
	if freed, err = s.removeFile(ctx, file); err != nil {
		return failed(err)
	}

	s.recordModeration(c, user, audit.ActionFileRemoved, "attachment", id.String(), map[string]any{
		"uploader": file.UploaderAddress, "size": file.Size, "room": file.RoomID.String(), "reason": reason,
	})
	return freed, ""
}
