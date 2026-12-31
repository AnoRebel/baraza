package httpapi

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"
	"uuid"

	"github.com/labstack/echo/v5"

	"github.com/AnoRebel/baraza/server/internal/attachments"
	"github.com/AnoRebel/baraza/server/internal/authz"

	"github.com/AnoRebel/baraza/server/internal/notify"
	"github.com/AnoRebel/baraza/server/internal/rooms"
)

type forwardRequest struct {
	forAccount
	// To is where the message is being forwarded, as a room identifier.
	To string `json:"to"`
	// Comment is what the forwarder wants to say alongside it.
	Comment string `json:"comment,omitempty"`
	// ClientToken makes a retried forward produce one message rather than two.
	ClientToken string `json:"clientToken,omitempty"`
}

/*
handleForward sends a copy of a message to another conversation.

A copy rather than a link. A link would keep the forwarded message tied to the
original — changing when it is edited, disappearing when it is deleted, and
readable only by people who can see where it came from, which would either leak
a private room or show an empty box.
*/
func (s *Server) handleForward(c *echo.Context) error {
	user, _ := currentUser(c)

	fromRoomID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "no such room")
	}

	var request forwardRequest
	if err := c.Bind(&request); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "the request body could not be read")
	}
	if err := request.refuse(user); err != nil {
		return err
	}

	toRoomID, err := uuid.Parse(request.To)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "that is not a room to forward to")
	}

	/*
		Posting into the destination, checked here because the route's own
		channel is the source. Forwarding would otherwise be a way to post in a
		channel somebody may only read: copy a message from anywhere into it.
	*/
	if decision := currentPermissions(c).AllowsChannel(authz.PermChannelPost, toRoomID); !decision.Allowed {
		return echo.NewHTTPError(http.StatusForbidden, decision.Error())
	}
	if err := s.mayPost(c.Request().Context(), toRoomID, user.ID); err != nil {
		return err
	}

	// A retry is answered with what was sent, before its comment is judged again.
	sent, err := s.rooms.Submitted(c.Request().Context(), toRoomID, user.ID, request.ClientToken)
	if err != nil {
		return roomError(err)
	}
	if sent != nil {
		return c.JSON(http.StatusCreated, messageResponseOf(*sent))
	}

	// The comment is written now, and held to what any message is.
	filtered, err := s.applyContentFilter(c.Request().Context(), request.Comment)
	if err != nil {
		return err
	}

	event, err := s.rooms.Forward(
		c.Request().Context(), fromRoomID, toRoomID, user.ID,
		c.Param("eventId"), filtered.Body, request.ClientToken)
	if err != nil {
		return roomError(err)
	}

	// Stored, so what follows is done whether or not the connection lasts.
	ctx, cancel := detached(c.Request().Context(), backgroundLimit)
	defer cancel()

	if filtered.Flagged {
		s.flagForReview(ctx, toRoomID, event.ID,
			s.rooms.UserAddress(user.Username), filtered.Matched, filtered.Body)
	}

	// Whoever wrote it hears that it has been repeated elsewhere. Where it
	// went is deliberately not said: the destination may be a room they cannot
	// see, and naming it would disclose that the room exists.
	if s.notify != nil {
		if original, err := s.rooms.EventInRoom(ctx, fromRoomID, c.Param("eventId")); err == nil &&
			original.SenderID != nil {
			s.notify.About(ctx, *original.SenderID, user.ID,
				s.rooms.UserAddress(user.Username), fromRoomID, original.ID,
				notify.ReasonForward, "")
		}
	}

	s.publishEvent(ctx, event)

	return c.JSON(http.StatusCreated, messageResponseOf(event))
}

type scheduleRequest struct {
	// Refused before this is read, with everything else that posts.
	forAccount
	Body        string   `json:"body"`
	Attachments []string `json:"attachments,omitempty"`
	// ThreadRoot keeps a scheduled reply a reply.
	ThreadRoot string `json:"threadRoot,omitempty"`
	// SendAt is when to send it, as RFC 3339. An absolute instant rather than
	// a delay, so a request that is slow to arrive still sends when meant.
	SendAt string `json:"sendAt"`
}

type scheduledResponse struct {
	ID          string   `json:"id"`
	RoomID      string   `json:"roomId"`
	Body        string   `json:"body"`
	Attachments []string `json:"attachments,omitempty"`
	ThreadRoot  string   `json:"threadRoot,omitempty"`
	SendAt      int64    `json:"sendAt"`
}

func (s *Server) handleScheduleMessage(c *echo.Context) error {
	user, _ := currentUser(c)

	roomID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "no such room")
	}

	var request scheduleRequest
	if err := c.Bind(&request); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "the request body could not be read")
	}

	sendAt, err := time.Parse(time.RFC3339, request.SendAt)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest,
			"when to send it, as a date and time")
	}

	attachmentIDs := make([]uuid.UUID, 0, len(request.Attachments))
	for _, raw := range request.Attachments {
		id, err := uuid.Parse(raw)
		if err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "that is not an attachment")
		}
		attachmentIDs = append(attachmentIDs, id)
	}

	/*
		Filtered when it is scheduled rather than when it is sent.

		Blocking has to refuse while somebody is here to be told: a message
		accepted now and silently dropped in an hour is a message its author
		believes was sent. Masking applies now for the same reason — what they
		scheduled is what they can see they scheduled.

		The cost is that a word added to the list afterwards does not catch
		what is already queued. That is the right trade: the alternative
		refuses a message with nobody to tell.

		The captions on its files are judged with it, for refusing. They are
		masked as the message goes, since they can be written until then. A
		message naming a file its author may not send is never sent, so there is
		nothing in that one to judge.
	*/
	var files []rooms.FileRef
	if len(attachmentIDs) > 0 {
		files, err = s.describeUploads(c.Request().Context(), user.ID, roomID, attachmentIDs)
		if err != nil && !errors.Is(err, attachments.ErrNotFound) {
			return attachmentError(err)
		}
	}
	filtered, err := s.applyContentFilter(c.Request().Context(),
		append([]string{request.Body}, captionsOf(files)...)...)
	if err != nil {
		return err
	}

	scheduled, err := s.rooms.Schedule(
		c.Request().Context(), roomID, user.ID,
		filtered.Body, filtered.Matched, attachmentIDs, request.ThreadRoot, sendAt)

	switch {
	case errors.Is(err, rooms.ErrScheduledInThePast):
		return echo.NewHTTPError(http.StatusBadRequest, "that time has already passed")
	case errors.Is(err, rooms.ErrScheduledTooFar):
		return echo.NewHTTPError(http.StatusBadRequest, "that is too far ahead to schedule")
	case err != nil:
		return roomError(err)
	}

	return c.JSON(http.StatusCreated, scheduledResponseOf(scheduled))
}

// handleListScheduled returns somebody's own outstanding messages.
func (s *Server) handleListScheduled(c *echo.Context) error {
	user, _ := currentUser(c)

	scheduled, err := s.rooms.ScheduledFor(c.Request().Context(), user.ID)
	if err != nil {
		return err
	}

	response := make([]scheduledResponse, 0, len(scheduled))
	for _, item := range scheduled {
		response = append(response, scheduledResponseOf(item))
	}

	return c.JSON(http.StatusOK, response)
}

func (s *Server) handleCancelScheduled(c *echo.Context) error {
	user, _ := currentUser(c)

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "no such scheduled message")
	}

	err = s.rooms.CancelScheduled(c.Request().Context(), id, user.ID)
	if errors.Is(err, rooms.ErrNoSuchScheduledMessage) {
		return echo.NewHTTPError(http.StatusNotFound, "no such scheduled message")
	}
	if err != nil {
		return err
	}

	return c.NoContent(http.StatusNoContent)
}

type changeScheduledRequest struct {
	// Body rewords the message. Absent keeps it as it was.
	Body *string `json:"body,omitempty"`
	// SendAt moves it, as an RFC 3339 time. Absent keeps it as it was.
	SendAt string `json:"sendAt,omitempty"`
}

// handleChangeScheduled rewords or moves one of somebody's own scheduled messages.
func (s *Server) handleChangeScheduled(c *echo.Context) error {
	user, _ := currentUser(c)
	ctx := c.Request().Context()

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "no such scheduled message")
	}

	var request changeScheduledRequest
	if err := c.Bind(&request); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "the request body could not be read")
	}

	var sendAt *time.Time
	if request.SendAt != "" {
		at, err := time.Parse(time.RFC3339, request.SendAt)
		if err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "when to send it, as a date and time")
		}
		sendAt = &at
	}

	// Filtered on the way in, as scheduling it was: a reworded message is a
	// message written now, and is held to what one written now would be.
	var body *string
	var matched []string
	if request.Body != nil {
		filtered, err := s.applyContentFilter(ctx, *request.Body)
		if err != nil {
			return err
		}
		body, matched = &filtered.Body, filtered.Matched
	}

	changed, err := s.rooms.ChangeScheduled(ctx, id, user.ID, body, matched, sendAt)
	switch {
	case errors.Is(err, rooms.ErrNoSuchScheduledMessage):
		return echo.NewHTTPError(http.StatusNotFound, "no such scheduled message")
	case errors.Is(err, rooms.ErrScheduledInThePast):
		return echo.NewHTTPError(http.StatusBadRequest, "that time has already passed")
	case errors.Is(err, rooms.ErrScheduledTooFar):
		return echo.NewHTTPError(http.StatusBadRequest, "that is too far ahead to schedule")
	case err != nil:
		return err
	}

	return c.JSON(http.StatusOK, scheduledResponseOf(changed))
}

/*
handleSendScheduledNow sends one of somebody's scheduled messages immediately.

Answers with the message as sent. A refusal at send time — they have been
banned, or may no longer post there — is the same refusal the delivery pass
would have met, and is said now, while the author is here to read it.

A caption the content filter blocks by now is refused too, before the message is
taken from those waiting, so that it can still be changed. Its own words are
not judged again: they were as they were written, and go as they would when due.
*/
func (s *Server) handleSendScheduledNow(c *echo.Context) error {
	user, _ := currentUser(c)

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "no such scheduled message")
	}

	if err := s.checkScheduledCaptions(c.Request().Context(), id, user.ID); err != nil {
		return err
	}

	event, err := s.rooms.SendScheduledNow(c.Request().Context(), id, user.ID, s.scheduledDelivery(), s.log)
	switch {
	case errors.Is(err, rooms.ErrNoSuchScheduledMessage):
		return echo.NewHTTPError(http.StatusNotFound, "no such scheduled message")
	case err != nil:
		return echo.NewHTTPError(http.StatusConflict, err.Error())
	}

	return c.JSON(http.StatusCreated, messageResponseOf(event))
}

// checkScheduledCaptions refuses a scheduled message with a caption the content
// filter blocks. Anything else that stops it is for sending it to say.
func (s *Server) checkScheduledCaptions(ctx context.Context, id, senderID uuid.UUID) error {
	scheduled, err := s.rooms.ScheduledFor(ctx, senderID)
	if err != nil {
		return err
	}
	at := slices.IndexFunc(scheduled, func(message rooms.ScheduledMessage) bool { return message.ID == id })
	if at < 0 || len(scheduled[at].AttachmentIDs) == 0 {
		return nil
	}
	files, err := s.describeUploads(ctx, senderID, scheduled[at].RoomID, scheduled[at].AttachmentIDs)
	if errors.Is(err, attachments.ErrNotFound) {
		return nil
	}
	if err != nil {
		return attachmentError(err)
	}
	_, err = s.applyContentFilter(ctx, captionsOf(files)...)
	return err
}

func scheduledResponseOf(scheduled rooms.ScheduledMessage) scheduledResponse {
	response := scheduledResponse{
		ID:         scheduled.ID.String(),
		RoomID:     scheduled.RoomID.String(),
		Body:       scheduled.Body,
		ThreadRoot: scheduled.ThreadRootID,
		SendAt:     scheduled.SendAt,
	}
	for _, id := range scheduled.AttachmentIDs {
		response.Attachments = append(response.Attachments, id.String())
	}
	return response
}
