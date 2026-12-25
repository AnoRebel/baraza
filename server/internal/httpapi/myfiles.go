package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"uuid"

	"github.com/labstack/echo/v5"

	"github.com/AnoRebel/baraza/server/internal/attachments"
	"github.com/AnoRebel/baraza/server/internal/rooms"
	"github.com/AnoRebel/baraza/server/internal/settings"
)

// myFileResponse is one of somebody's own files, wherever they shared it.
type myFileResponse struct {
	listedFileResponse
	// State is where the file stands: sent, unsent, scheduled, disappearing or
	// cover.
	State string `json:"state"`
	// Room is the conversation the file is in, and null where its uploader can
	// no longer see that. The room of a cover is its event.
	Room *fileRoomResponse `json:"room"`
	// SameFile is alike for files with the same content, whose space is only
	// freed with the last of them. Absent from a file there is one of, and
	// from a disappearing one, which it would say the content of.
	SameFile string `json:"sameFile,omitempty"`
	// Shared says that other servers may have a copy.
	Shared bool `json:"shared,omitempty"`
}

type fileRoomResponse struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	// Member says whether the requester is in it, which opening the file or
	// its message takes.
	Member bool `json:"member"`
}

type myFilesResponse struct {
	Files []myFileResponse `json:"files"`
	// Next asks for the page after this one, and is empty on the last.
	Next string `json:"next"`
	// Used is what all the files and uploads take, and Limit what they may
	// take, zero for no limit: the figures attaching a file shows.
	Used      int64             `json:"used"`
	Limit     int64             `json:"limit"`
	Uploading uploadingResponse `json:"uploading"`
}

// uploadingResponse is the files still being uploaded, whose whole size is
// already set aside for them.
type uploadingResponse struct {
	Count int64 `json:"count"`
	Bytes int64 `json:"bytes"`
}

/*
handleMyFiles lists everything of the requester's that takes space, largest
first or newest first, with what it comes to.

Files in conversations they have left are listed too: the space is still theirs
to free.
*/
func (s *Server) handleMyFiles(c *echo.Context) error {
	user, _ := currentUser(c)
	ctx := c.Request().Context()

	ask, err := askedListing(c)
	if err != nil {
		return err
	}
	ask.UploaderID, ask.ReaderID = &user.ID, user.ID
	switch c.QueryParam("sort") {
	case "", "size":
		ask.BySize = true
	case "newest":
	default:
		return echo.NewHTTPError(http.StatusBadRequest, "sort is size or newest")
	}

	files, next, err := s.attachments.List(ctx, ask)
	if err != nil {
		return listingError(err)
	}
	used, err := s.usedBy(ctx, user.ID)
	if err != nil {
		return err
	}
	uploading, err := s.queries.PendingUploadsBy(ctx, user.ID)
	if err != nil {
		return err
	}

	response := myFilesResponse{
		Files: make([]myFileResponse, 0, len(files)), Next: next,
		Used: used, Limit: s.limitFor(ctx, settings.FilesQuotaPerPersonBytes),
		Uploading: uploadingResponse{Count: uploading.Files, Bytes: uploading.Bytes},
	}
	names := newNameBook(s.rooms)
	places := map[uuid.UUID]filePlace{}
	for _, file := range files {
		place, known := places[file.RoomID]
		if !known {
			if place, err = s.filePlace(ctx, file.RoomID, user.ID); err != nil {
				return err
			}
			places[file.RoomID] = place
		}

		mayDelete := file.State != attachments.FileScheduled && file.State != attachments.FileCover
		mine := myFileResponse{
			State: file.State, Room: place.room, Shared: place.shared && file.EventID != "",
		}
		if file.State == attachments.FileDisappearing {
			mine.listedFileResponse = unnamedFileResponse(file, mayDelete)
		} else {
			mine.listedFileResponse = s.listedFileResponse(ctx, names, file, mayDelete)
			if file.Copies > 1 {
				mine.SameFile = sameFile(file.StorageKey)
			}
		}
		// Said of every file here, where it is always the requester's own.
		mine.Copies = file.Copies
		response.Files = append(response.Files, mine)
	}
	return c.JSON(http.StatusOK, response)
}

/*
unnamedFileResponse is a file on a message that disappears once it is read:
how large it is and of what type, and nothing that says what is in it, or
fetches it, or leads to the message.

Built up rather than blanked out, so that what a file says of itself later is
not said here until somebody decides that it may be.
*/
func unnamedFileResponse(file attachments.Listed, mayDelete bool) listedFileResponse {
	return listedFileResponse{
		attachmentResponse: attachmentResponse{
			ID:          file.ID.String(),
			ContentType: file.ContentType,
			Kind:        attachments.Kind(file.ContentType, file.Filename),
			Size:        file.Size,
		},
		CreatedAt: file.CreatedAt.UTC(),
		MayDelete: mayDelete,
	}
}

// sameFile tells files with the same content apart from others, without
// giving out the name they are stored under.
func sameFile(storageKey string) string {
	digest := sha256.Sum256([]byte("same file " + storageKey))
	return hex.EncodeToString(digest[:8])
}

// filePlace is a conversation as somebody's own file in it needs it told.
type filePlace struct {
	// room is nil where they can no longer see it.
	room *fileRoomResponse
	// shared says that other servers have copies of what was sent there, which
	// is so whether or not they can still see it.
	shared bool
}

func (s *Server) filePlace(ctx context.Context, roomID, userID uuid.UUID) (filePlace, error) {
	room, err := s.rooms.ByID(ctx, roomID)
	if errors.Is(err, rooms.ErrRoomNotFound) {
		// Deleted since the files were read, and they with it.
		return filePlace{}, nil
	}
	if err != nil {
		return filePlace{}, err
	}
	place := filePlace{shared: room.Federated || !s.rooms.HostedHere(room)}

	_, err = s.rooms.RequireMembership(ctx, roomID, userID)
	switch {
	case errors.Is(err, rooms.ErrRoomNotFound):
		return place, nil
	case err != nil && !errors.Is(err, rooms.ErrNotAMember):
		return filePlace{}, err
	}
	place.room = &fileRoomResponse{ID: room.ID.String(), Name: room.Name, Kind: room.Kind, Member: err == nil}
	return place, nil
}
