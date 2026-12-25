package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"

	"github.com/AnoRebel/baraza/server/internal/attachments"
	"github.com/AnoRebel/baraza/server/internal/audit"
	"github.com/AnoRebel/baraza/server/internal/authz"
	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/realtime"
	"github.com/AnoRebel/baraza/server/internal/rooms"
)

type fileDeletedResponse struct {
	// FreedBytes is the room this made: nothing while the same file is still
	// kept somewhere else.
	FreedBytes int64 `json:"freedBytes"`
}

// fileHeldResponse refuses to delete a file something else is using.
type fileHeldResponse struct {
	Message string `json:"message"`
	// Code says what: file_scheduled or file_is_cover.
	Code string `json:"code"`
}

/*
handleDeleteAttachment deletes one file and keeps the message it was sent on.

Whoever uploaded it may, and so may somebody who could delete the message it is
on, which is the rule listedFileResponse.MayDelete tells a client. An uploader
may even where they are no longer in the conversation: it is still their file.
To anybody else outside it, the file does not exist.
*/
func (s *Server) handleDeleteAttachment(c *echo.Context) error {
	user, _ := currentUser(c)
	ctx := c.Request().Context()
	absent := echo.NewHTTPError(http.StatusNotFound, "no such attachment")

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return absent
	}
	file, err := s.attachments.Get(ctx, id)
	if err != nil {
		return attachmentError(err)
	}

	own := file.UploaderID == user.ID
	if !own {
		_, err := s.rooms.RequireMembership(ctx, file.RoomID, user.ID)
		if errors.Is(err, rooms.ErrNotAMember) || errors.Is(err, rooms.ErrRoomNotFound) {
			return absent
		}
		if err != nil {
			return err
		}
		// Nobody else is shown a file that has not been sent.
		if file.EventID == "" {
			return absent
		}
	}

	if file.EventID != "" {
		gone, err := s.messageGone(ctx, file.EventID)
		if err != nil {
			return err
		}
		if gone {
			return absent
		}
	}

	if !own {
		decision := currentPermissions(c).AllowsChannel(authz.PermMessageDeleteAny, file.RoomID)
		if !decision.Allowed {
			return echo.NewHTTPError(http.StatusForbidden, decision.Error())
		}
	}

	held, err := s.fileHeld(ctx, file)
	if err != nil {
		return err
	}
	if held != nil {
		return c.JSON(http.StatusConflict, *held)
	}

	// Finished even if whoever asked has gone, or a file would be deleted with
	// nobody told and nothing written in the audit log.
	freed, err := s.removeFile(ctx, file)
	if errors.Is(err, attachments.ErrHeld) {
		// Something came to need it since that was asked.
		if held, err = s.fileHeld(ctx, file); held != nil {
			return c.JSON(http.StatusConflict, *held)
		} else if err == nil {
			err = echo.NewHTTPError(http.StatusConflict, "something else has begun to use this file; try again")
		}
	}
	if err != nil {
		return attachmentError(err)
	}

	// Somebody deleting their own file is ordinary use, and not recorded.
	if !own {
		ctx, cancel := detached(ctx, deletionLimit)
		defer cancel()
		c.SetRequest(c.Request().WithContext(ctx))
		s.recordModeration(c, user, audit.ActionFileRemoved, "attachment", id.String(), map[string]any{
			"uploader": file.UploaderAddress, "size": file.Size, "room": file.RoomID.String(),
		})
	}
	return c.JSON(http.StatusOK, fileDeletedResponse{FreedBytes: freed})
}

// fileHeld says what is using a file, which keeps it from being deleted, or nil
// where nothing is.
func (s *Server) fileHeld(ctx context.Context, file *attachments.Attachment) (*fileHeldResponse, error) {
	switch _, err := s.queries.IsCalendarCover(ctx, &file.ID); {
	case err == nil:
		return &fileHeldResponse{
			Message: "this file is the cover of an event; change the event to remove it", Code: "file_is_cover",
		}, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, err
	}
	scheduled, err := s.queries.IsAttachmentScheduled(ctx, dbgen.IsAttachmentScheduledParams{
		UploaderID: file.UploaderID, AttachmentID: file.ID,
	})
	if err != nil || !scheduled {
		return nil, err
	}
	return &fileHeldResponse{
		Message: "this file is on a message that has still to be sent; change that message to remove it",
		Code:    "file_scheduled",
	}, nil
}

// messageGone reports whether a message was deleted, or has expired and is
// waiting for the sweep that removes it.
func (s *Server) messageGone(ctx context.Context, eventID string) (bool, error) {
	event, err := s.rooms.Event(ctx, eventID)
	if err != nil {
		return false, err
	}
	if event.RedactedAt != nil {
		return true, nil
	}
	if s.moderation == nil {
		return false, nil
	}
	lifetimes, err := s.moderation.LifetimesFor(ctx, []string{eventID})
	if err != nil {
		return false, err
	}
	expires := lifetimes[eventID].ExpiresAt
	return !expires.IsZero() && !expires.After(time.Now()), nil
}

/*
removeFile deletes one file and tells whoever has its conversation open,
returning how much room that made.

Who may is for the caller to have decided. Only this node's connections are
told: anybody else sees it the next time they read the message, which says what
was removed from it. They are told even where whoever asked has gone. One that
something else holds on to is given up on, as a message's deletion is.
*/
func (s *Server) removeFile(ctx context.Context, file *attachments.Attachment) (freed int64, err error) {
	limited, cancel := detached(ctx, deletionLimit)
	defer cancel()
	freed, err = s.attachments.Remove(limited, file.ID)
	if err != nil || file.EventID == "" || s.hub == nil {
		return freed, err
	}

	// What follows has as long again: it cannot be asked for a second time.
	ctx, cancel = detached(ctx, deletionLimit)
	defer cancel()
	event, err := s.rooms.Event(ctx, file.EventID)
	if err != nil {
		// The file is gone, and saying otherwise because nobody could be told
		// would have it asked for again.
		s.log.Error("cannot tell anybody that a file was removed", "attachment", file.ID, "error", err)
		return freed, nil
	}
	payload, err := json.Marshal(map[string]string{
		"eventId":      file.EventID,
		"attachmentId": file.ID.String(),
		"group":        string(attachments.GroupOf(attachments.Kind(file.ContentType, file.Filename))),
	})
	if err != nil {
		return freed, nil
	}
	s.hub.Publish(ctx, file.RoomID, realtime.Frame{
		Type: realtime.FrameFileRemoved, Room: event.RoomAddress, RoomID: file.RoomID.String(), Payload: payload,
	}, s.hiddenFrom(ctx, event)...)
	return freed, nil
}
