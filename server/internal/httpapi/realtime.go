package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"
	"uuid"

	"github.com/labstack/echo/v5"

	"github.com/AnoRebel/baraza/server/internal/apitokens"
	"github.com/AnoRebel/baraza/server/internal/attachments"
	"github.com/AnoRebel/baraza/server/internal/authz"
	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/events"
	"github.com/AnoRebel/baraza/server/internal/identity"
	"github.com/AnoRebel/baraza/server/internal/notify"
	"github.com/AnoRebel/baraza/server/internal/realtime"
	"github.com/AnoRebel/baraza/server/internal/rooms"
)

// maxReplayEvents bounds how far back a reconnecting client may be replayed.
//
// Beyond this the client is told to resynchronise instead. Replaying an
// unbounded history would let a client that has been away for a month pull the
// entire room through one connection, which is slow for them and expensive for
// everyone else.
const maxReplayEvents = 500

// roomReplayer adapts the rooms service to what the realtime server needs.
//
// It exists so the realtime package depends on an interface it defines rather
// than on the rooms package, keeping the transport independent of the domain.
type roomReplayer struct {
	rooms       *rooms.Service
	attachments *attachments.Service
}

// CanSubscribe reports whether a connection may receive a room's events.
func (r roomReplayer) CanSubscribe(ctx context.Context, conn *realtime.Connection, roomID uuid.UUID) (bool, error) {
	// Membership rather than visibility: a public room is visible to everyone
	// on the server, but only members receive its live events.
	if _, err := r.rooms.RequireMembership(ctx, roomID, conn.UserID); err != nil {
		// A refusal is not an error here; the caller only needs to know the
		// answer is no, and must not learn whether the room exists.
		return false, nil
	}

	/*
		And allowed to read it, which membership alone does not settle: an
		operator can withdraw channel.read for one channel, and a program may
		have been given less than its account. The live connection honours it as
		the timeline does. Checked when the subscription is made, so a permission
		withdrawn later takes effect on the next connection rather than mid-stream.
	*/
	permissions, err := conn.Rights(ctx)
	if err != nil {
		return false, err
	}
	return permissions.AllowsChannel(authz.PermChannelRead, roomID).Allowed, nil
}

// EventsSince returns what a client missed, reporting whether the gap was
// small enough to replay.
func (r roomReplayer) EventsSince(
	ctx context.Context,
	conn *realtime.Connection,
	roomID uuid.UUID,
	afterSequence int64,
) ([]realtime.Frame, bool, error) {
	room, err := r.rooms.Visible(ctx, roomID, conn.UserID)
	if err != nil {
		return nil, false, err
	}
	permissions, err := conn.Rights(ctx)
	if err != nil {
		return nil, false, err
	}

	missed, err := r.rooms.EventsSince(ctx, roomID, conn.UserID, afterSequence, blocksApply(room, permissions))
	if err != nil {
		return nil, false, err
	}

	if len(missed) > maxReplayEvents {
		// Too far behind. Saying so is essential: quietly sending a truncated
		// stream would leave the client with a hole it cannot detect.
		return nil, false, nil
	}

	frames := make([]realtime.Frame, 0, len(missed))
	names := newNameBook(r.rooms)
	for _, event := range missed {
		frame, err := eventFrame(event, filesOn(ctx, r.attachments, event), names.sender(ctx, event))
		if err != nil {
			return nil, false, err
		}
		frames = append(frames, frame)
	}

	return frames, true, nil
}

// eventFrame renders a stored event as a frame for the wire.
//
// Its files are passed in rather than looked up here, so that the two callers
// — live delivery and replay after a reconnection — decide for themselves how
// to fetch them. A frame without them would show a message arriving with its
// files missing until the page was reloaded. The sender's name is passed in for
// the same reason, and is empty for a sender on another server.
func eventFrame(event dbgen.Event, files messageFiles, senderName string) (realtime.Frame, error) {
	body := map[string]any{
		"id":        event.ID,
		"type":      event.Type,
		"sender":    event.SenderAddress,
		"content":   json.RawMessage(event.Content),
		"createdAt": event.CreatedAt,
		"redacted":  event.RedactedAt != nil,
	}
	if senderName != "" {
		body["senderName"] = senderName
	}
	if len(files.held) > 0 {
		body["attachments"] = files.held
	}
	if len(files.removed) > 0 {
		body["removedFiles"] = files.removed
	}
	// Whom a new message names, so that a client can tell somebody at once
	// that they were addressed. The rules for that are kept here alone.
	if events.Type(event.Type) == events.TypeMessageSent {
		var content struct {
			Body string `json:"body"`
		}
		if json.Unmarshal(event.Content, &content) == nil {
			if names := notify.MentionsIn(content.Body); len(names) > 0 {
				body["mentions"] = names
			}
		}
	}
	// A reply names the thread it belongs to, so a client can keep it out of
	// the channel timeline rather than showing it in both places.
	if event.ThreadRootID != nil {
		body["threadRoot"] = *event.ThreadRootID
	}

	payload, err := json.Marshal(body)
	if err != nil {
		return realtime.Frame{}, fmt.Errorf("encode event frame: %w", err)
	}

	return realtime.Frame{
		Type:     realtime.FrameEvent,
		Room:     event.RoomAddress,
		RoomID:   event.RoomID.String(),
		Sequence: event.Sequence,
		Payload:  payload,
	}, nil
}

// handleWebSocket upgrades an authenticated request to a live connection.
func (s *Server) handleWebSocket(c *echo.Context) error {
	user, ok := currentUser(c)
	if !ok {
		return echo.NewHTTPError(http.StatusUnauthorized, "authentication is required")
	}

	// Same-origin is the normal deployment, so an empty list means only this
	// server's own origin. A browser applies no same-origin policy to
	// WebSockets, so this list is what stops another site opening one.
	origins := s.config.AllowedOrigins
	if len(origins) == 0 {
		origins = []string{s.serverName()}
	}

	conn := realtime.NewConnection(user.ID)
	conn.Rights = func(ctx context.Context) (authz.Permissions, error) {
		return s.authz.PermissionsFor(ctx, user.ID)
	}
	presented := sessionToken(c)
	conn.Ended = func(ctx context.Context) bool {
		_, _, err := s.identity.AuthenticatedUser(ctx, presented)
		return errors.Is(err, identity.ErrSessionInvalid)
	}
	if token, ok := currentAPIToken(c); ok {
		conn.Ended = func(ctx context.Context) bool {
			_, _, err := s.apiTokens.Resolve(ctx, presented)
			return errors.Is(err, apitokens.ErrTokenInvalid)
		}
		conn.Rights = func(ctx context.Context) (authz.Permissions, error) {
			return s.tokenRights(ctx, user.ID, token)
		}
		conn.Permits = func(frame realtime.Frame) bool { return s.tokenMayHave(token, conn, frame) }
	}
	// Said only where it is so: a client that is not answered raises what it
	// raises from the messages themselves.
	if c.QueryParam(noticesQuery) == "1" && s.notify != nil {
		conn.Notices = true
		now := time.Now()
		c.Response().Header().Set(noticesHeader, "1")
		c.Response().Header().Set(timeHeader, strconv.FormatInt(now.UnixMilli(), 10))
		if since, asked := missedFrom(c.QueryParam(sinceQuery), now); asked {
			ctx := c.Request().Context()
			conn.Opened = func() { s.tellMissed(ctx, conn, since) }
		}
	}
	return s.realtime.Handle(c.Response(), c.Request(), conn, origins)
}

/*
closeEnded ends what was made with a session or a token of a person that is
over: the live connections opened with it, on every node, and the devices
registered with it. Called wherever one is ended, once it has been.
*/
func (s *Server) closeEnded(ctx context.Context, userID uuid.UUID) {
	// Seen through even if whoever asked has gone.
	ctx, cancel := detached(ctx, backgroundLimit)
	defer cancel()
	// Not sent to from this moment whether or not it is removed.
	if s.push != nil {
		if err := s.push.EndOver(ctx, userID); err != nil {
			s.log.Warn("could not remove the devices of a session or a token that ended", "userId", userID, "error", err)
		}
	}
	if s.hub == nil {
		return
	}
	s.hub.CloseEnded(ctx, userID)
	if s.broker == nil {
		return
	}
	if err := s.broker.Announce(ctx, realtime.Announcement{UserID: userID.String()}); err != nil {
		s.log.Warn("could not tell the other nodes that a session or a token ended", "userId", userID, "error", err)
	}
}

// tokenRights is what a token may do now, as a request made with it would be
// held to: its scope within what its account holds, or its application's grant.
func (s *Server) tokenRights(ctx context.Context, userID uuid.UUID, token apitokens.Token) (authz.Permissions, error) {
	if token.ApplicationID == nil {
		held, err := s.authz.PermissionsFor(ctx, userID)
		return apitokens.Restrict(held, token.Scope), err
	}
	service := s.applicationService()
	if service == nil {
		return authz.Resolve(nil), nil
	}
	application, err := service.Get(ctx, *token.ApplicationID)
	if err != nil || application.State != "approved" {
		return authz.Resolve(nil), err
	}
	return service.Permissions(ctx, application)
}

/*
tokenMayHave is whether a program connected with a token may be sent a frame
meant for its account: whether it could read the same over HTTP.

What cannot be decided is not sent. The person has it on their own devices, and
the program can ask again.
*/
func (s *Server) tokenMayHave(token apitokens.Token, conn *realtime.Connection, frame realtime.Frame) bool {
	application := token.ApplicationID != nil
	switch frame.Type {
	case realtime.FrameTransferOffered, realtime.FrameTransferUpdated, realtime.FrameTransferSignal:
		// A transfer asks for no permission, and applications have none.
		return !application
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	held, err := conn.Rights(ctx)
	if err != nil {
		s.log.Error("cannot tell what a token may be sent", "userId", conn.UserID, "error", err)
		return false
	}
	about, err := uuid.Parse(frame.RoomID)
	named := err == nil

	switch frame.Type {
	case realtime.FramePrivate, realtime.FrameEvent, realtime.FrameNotice, realtime.FrameNoticeChanged:
		return named && held.AllowsChannel(authz.PermChannelRead, about).Allowed
	case realtime.FrameEventReminder:
		if application || !named {
			return false
		}
		viewer, err := s.calendar.LoadViewer(ctx, conn.UserID, held)
		if err != nil {
			return false
		}
		_, err = s.calendar.Get(ctx, viewer, about)
		return err == nil
	}
	// What is left is about a call, and some of it names no conversation.
	if application {
		return false
	}
	if named {
		return held.AllowsChannel(authz.PermCallJoin, about).Allowed
	}
	return held.AllowsServer(authz.PermCallJoin).Allowed
}

/*
blocksApply is whether somebody with these permissions is kept from seeing, in
a room, the messages of people they have blocked.

Not where they moderate: a moderator who could not see part of a conversation
could not moderate it. And not in a direct conversation, which keeps its
history; a block already stops new messages there.
*/
func blocksApply(room dbgen.Room, permissions authz.Permissions) bool {
	return room.Kind != "direct" &&
		!permissions.AllowsChannel(authz.PermMessageDeleteAny, room.ID).Allowed
}

// hideFrom reports whether the caller's blocks apply in a room; see blocksApply.
func (s *Server) hideFrom(c *echo.Context, room dbgen.Room) bool {
	return blocksApply(room, currentPermissions(c))
}

/*
hiddenFrom is who a new event is kept from: the room's members who have blocked
whoever sent the message, less those who moderate there.

An edit or an update is hidden with the message it changes, since it carries the
new text, and whose message that is decides: a blocked moderator's edit of
somebody else's still arrives. A deletion goes to everybody, or blocking a
moderator would keep what they removed on screen.

A failure hides nothing and is logged. Not being able to read who has blocked
whom must not stop a conversation for everybody in it.
*/
func (s *Server) hiddenFrom(ctx context.Context, event dbgen.Event) []uuid.UUID {
	return slices.DeleteFunc(s.blockersOf(ctx, event), func(blocker uuid.UUID) bool {
		permissions, err := s.authz.PermissionsFor(ctx, blocker)
		return s.moderates(event, blocker, permissions, err)
	})
}

// hiddenLive is hiddenFrom for each live connection, by its own rights: a
// moderator's program is let past their blocks only if it may moderate too.
func (s *Server) hiddenLive(ctx context.Context, event dbgen.Event) func(*realtime.Connection) bool {
	blockers := s.blockersOf(ctx, event)
	return func(conn *realtime.Connection) bool {
		if !slices.Contains(blockers, conn.UserID) {
			return false
		}
		permissions, err := conn.Rights(ctx)
		return !s.moderates(event, conn.UserID, permissions, err)
	}
}

// moderates is whether somebody with these permissions is shown an event
// whoever sent it. It is so where they could not be read; see hiddenFrom.
func (s *Server) moderates(event dbgen.Event, userID uuid.UUID, permissions authz.Permissions, err error) bool {
	if err != nil {
		s.log.Error("cannot tell whether somebody moderates a channel",
			"userId", userID, "roomId", event.RoomID, "error", err)
		return true
	}
	return permissions.AllowsChannel(authz.PermMessageDeleteAny, event.RoomID).Allowed
}

// blockersOf is who has blocked the sender of the message an event shows.
func (s *Server) blockersOf(ctx context.Context, event dbgen.Event) []uuid.UUID {
	switch events.Type(event.Type) {
	case events.TypeMessageSent, events.TypeMessageEdited, events.TypeMessageUpdated:
	default:
		return nil
	}

	blockers, err := s.queries.ListBlockersOf(ctx, event.ID)
	if err != nil {
		if !calledOff(ctx) {
			s.log.Error("cannot read who has blocked a message's sender",
				"eventId", event.ID, "error", err)
		}
		return nil
	}

	// Usually nobody, so permissions are resolved for few people if any.
	return blockers
}

/*
emptiedChange is whether an event is an edit or an update whose content is gone.

It is shown to nobody live. There is nothing in it to show, and it no longer says
whose message it changed, so whom to keep it from cannot be told.
*/
func emptiedChange(event dbgen.Event) bool {
	switch events.Type(event.Type) {
	case events.TypeMessageEdited, events.TypeMessageUpdated:
		return event.RedactedAt != nil
	}
	return false
}

// publishEvent delivers a stored event to everyone entitled to see it.
//
// Failure to deliver live is logged rather than returned: the event is already
// in the log, so a client that misses it will receive it on reconnection. The
// send must not fail because a fanout did.
func (s *Server) publishEvent(ctx context.Context, event dbgen.Event) {
	if emptiedChange(event) {
		return
	}
	frame, err := eventFrame(event, filesOn(ctx, s.attachments, event), s.rooms.SenderName(ctx, event))
	if err != nil {
		s.log.Error("cannot render event for delivery",
			"eventId", event.ID, "error", err)
		return
	}
	s.hub.Publish(ctx, event.RoomID, frame, s.hiddenLive(ctx, event))

	// Every edit and every update passes here, whoever made it and wherever,
	// and only on the node that stored it: whoever was told of the message is
	// told what it says now, and search finds it by that.
	s.noticeEdited(ctx, event)
	if message := changedMessage(event); message != "" {
		s.inBackground(ctx, "index", func(ctx context.Context) { s.indexForSearch(ctx, message) })
	}

	// Webhooks are not queued here but where the event was stored, which
	// every event passes and not every event is published from: see
	// rooms.Service.OnAppended. Still once, by the node that stored it.

	/*
		And every other node, where there is one.

		Announced after delivering locally, so the people on this node see their
		own conversation at once rather than after a round trip through the
		database. On a single-node server the broker does nothing at all.

		Failure is logged rather than returned, for the same reason the local
		delivery is: the event is in the log, so anybody who misses the live
		frame receives it on reconnection. A message must not fail to send
		because a fanout did.
	*/
	if s.broker != nil {
		if err := s.broker.Announce(ctx, realtime.Announcement{
			EventID: event.ID,
			RoomID:  event.RoomID.String(),
		}); err != nil {
			s.log.Warn("could not tell the other nodes about an event",
				"eventId", event.ID, "error", err)
		}
	}
}

/*
deliverAnnounced shows this node's connections an event another node stored.

The announcement carries identifiers rather than the event, because NOTIFY
cannot carry a long message — so the event is read from the database both nodes
share, and rendered exactly as the node that stored it did.
*/
func (s *Server) deliverAnnounced(ctx context.Context, announcement realtime.Announcement) {
	if announcement.UserID != "" {
		if userID, err := uuid.Parse(announcement.UserID); err == nil && s.hub != nil {
			s.hub.CloseEnded(ctx, userID)
		}
		return
	}
	roomID, err := uuid.Parse(announcement.RoomID)
	if err != nil {
		s.log.Warn("an announcement named no room", "room", announcement.RoomID)
		return
	}

	/*
		Nothing is read unless somebody here is watching.

		Every node hears every announcement, and most concern rooms this node
		has no connection to. Checking first turns a database read per event per
		node into a read only where there is somebody to deliver to.
	*/
	if s.hub == nil || !s.hub.AnyoneWatching(roomID) {
		return
	}

	event, err := s.rooms.Event(ctx, announcement.EventID)
	if err != nil {
		s.log.Warn("could not read an event another node announced",
			"eventId", announcement.EventID, "error", err)
		return
	}
	if emptiedChange(event) {
		return
	}

	frame, err := eventFrame(event, filesOn(ctx, s.attachments, event), s.rooms.SenderName(ctx, event))
	if err != nil {
		s.log.Error("cannot render an announced event for delivery",
			"eventId", event.ID, "error", err)
		return
	}

	s.hub.Publish(ctx, event.RoomID, frame, s.hiddenLive(ctx, event))
}
