package httpapi

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"

	"github.com/AnoRebel/baraza/server/internal/audit"
	"github.com/AnoRebel/baraza/server/internal/authz"
	"github.com/AnoRebel/baraza/server/internal/cache"
	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/invitations"
	"github.com/AnoRebel/baraza/server/internal/rooms"
)

/*
Rate limits on trying invitations that do not work, by looking at one, redeeming
it or signing up with it, together. One that works counts for nothing: a room
full of people opening the same one shares an address, and is guessing at none.

Two, because the two secrets are not comparable. A link token is 256 bits:
guessing is not a strategy, and the limit exists only to stop somebody hammering
the endpoint. A code is about fifty bits and short enough to type, which puts
guessing within reach of a patient script — so it is limited far more strictly,
per address, and that is the difference the requirement asks for.
*/
var (
	redeemLinkPerAddress = cache.RateLimit{
		// Everybody at a meeting may be shown one that has run out, and must
		// still be let in by the next.
		Attempts: 300,
		Window:   time.Hour,
	}
	redeemCodePerAddress = cache.RateLimit{
		Attempts: 20,
		Window:   time.Hour,
		// A lockout as well, because a script that has burned its allowance
		// should not simply resume on the hour.
		LockoutAfter: 15 * time.Minute,
	}
)

// invitationResponse is an invitation, without its secret.
//
// The secret appears once, in the response to issuing it. Returning it from a
// listing would mean anybody who can list invitations can use them, which
// defeats storing them hashed.
type invitationResponse struct {
	ID     string `json:"id"`
	RoomID string `json:"roomId,omitempty"`
	// Token and Code are present only when an invitation has just been issued.
	Token string `json:"token,omitempty"`
	Code  string `json:"code,omitempty"`
	// URL is the link to share, built once so every client shares the same one.
	URL string `json:"url,omitempty"`

	CreatedBy string `json:"createdBy"`
	BoundTo   string `json:"boundTo,omitempty"`
	MaxUses   *int32 `json:"maxUses,omitempty"`
	Uses      int32  `json:"uses"`
	ExpiresAt string `json:"expiresAt,omitempty"`
	RevokedAt string `json:"revokedAt,omitempty"`
	// Usable says whether it would be accepted now, so a client can show a
	// withdrawn invitation as withdrawn rather than working.
	Usable bool `json:"usable"`
	// MakerStopped says it does not work because whoever made it may no longer
	// invite people, and would again if they may.
	MakerStopped bool   `json:"makerStopped,omitempty"`
	CreatedAt    string `json:"createdAt"`
}

type issueInvitationRequest struct {
	// BoundTo restricts the invitation to one email address, so forwarding it
	// does not work.
	BoundTo string `json:"boundTo,omitempty"`
	// MaxUses is how many times it may be accepted. Absent is unlimited.
	MaxUses *int32 `json:"maxUses,omitempty"`
	// ExpiresInHours is how long it lasts. Absent never expires.
	ExpiresInHours int `json:"expiresInHours,omitempty"`
	// WithCode issues a short code alongside the link, for reading aloud.
	WithCode bool `json:"withCode,omitempty"`
}

// readInvitationTerms reads what an invitation is to be. No body at all is one
// with no end; one that cannot be read, or makes no sense, is refused, since
// making the wrong invitation lets the wrong people in.
func readInvitationTerms(c *echo.Context) (invitations.Terms, error) {
	var request issueInvitationRequest
	if err := c.Bind(&request); err != nil {
		return invitations.Terms{}, echo.NewHTTPError(http.StatusBadRequest, "the request body could not be read")
	}
	if request.MaxUses != nil && *request.MaxUses < 1 {
		return invitations.Terms{}, echo.NewHTTPError(http.StatusBadRequest, "an invitation is for one use or more")
	}
	if request.ExpiresInHours < 0 || request.ExpiresInHours > int(invitations.MaxLifetime/time.Hour) {
		return invitations.Terms{}, echo.NewHTTPError(http.StatusBadRequest, "an invitation may last from an hour to a year")
	}
	return invitations.Terms{
		BoundTo:   request.BoundTo,
		MaxUses:   request.MaxUses,
		ExpiresIn: time.Duration(request.ExpiresInHours) * time.Hour,
		WithCode:  request.WithCode,
	}, nil
}

/*
handleIssueChannelInvitation creates a link, and optionally a code, for a
channel.

Takes the channel invite permission rather than mere membership: an invitation
admits somebody to a conversation, and who may extend that is the channel's
decision rather than any member's.
*/
func (s *Server) handleIssueChannelInvitation(c *echo.Context) error {
	user, _ := currentUser(c)
	ctx := c.Request().Context()

	roomID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "no such room")
	}

	// A member of the room, so an invitation cannot be issued to a channel the
	// issuer cannot see.
	room, err := s.rooms.RequireMembership(ctx, roomID, user.ID)
	if err != nil {
		return roomError(err)
	}
	// Who is in a channel is decided where it is hosted.
	if !s.rooms.HostedHere(room) {
		return echo.NewHTTPError(http.StatusConflict,
			"this channel belongs to another baraza, and only people there can invite somebody to it")
	}
	// An event's conversation is joined by answering the event, which is
	// where its capacity and invitations are kept; a link around them would
	// be a way in that neither knows about. A direct one is the people in it.
	if !s.rooms.Administrable(room) {
		return echo.NewHTTPError(http.StatusNotFound, "no such room")
	}
	if room.ArchivedAt != nil {
		return roomError(rooms.ErrArchived)
	}

	terms, err := readInvitationTerms(c)
	if err != nil {
		return err
	}

	terms.RoomID = &roomID
	issued, err := s.invitations.Issue(ctx, user.ID,
		s.rooms.UserAddress(user.Username), terms)
	if err != nil {
		return err
	}

	s.recordInvitation(c, user, issued, audit.ActionInvitationIssued)

	return c.JSON(http.StatusCreated, s.invitationResponseOf(issued))
}

// handleIssueServerInvitation creates an invitation to the server itself.
//
// For the registration policy that requires one. Takes the user-invite
// permission, since it admits somebody to the server rather than to a room.
func (s *Server) handleIssueServerInvitation(c *echo.Context) error {
	user, _ := currentUser(c)

	terms, err := readInvitationTerms(c)
	if err != nil {
		return err
	}

	issued, err := s.invitations.Issue(c.Request().Context(), user.ID,
		s.rooms.UserAddress(user.Username), terms)
	if err != nil {
		return err
	}

	s.recordInvitation(c, user, issued, audit.ActionInvitationIssued)

	return c.JSON(http.StatusCreated, s.invitationResponseOf(issued))
}

type redeemInvitationRequest struct {
	// Token is a link's secret; Code is the short one. One or the other.
	Token string `json:"token,omitempty"`
	Code  string `json:"code,omitempty"`
}

// secret is what was sent, and whether it is the short kind.
func (r redeemInvitationRequest) secret() (secret string, byCode bool) {
	if r.Token == "" && r.Code != "" {
		return r.Code, true
	}
	return r.Token, false
}

// invitationView is what an invitation is for, as somebody holding it is told.
type invitationView struct {
	// Kind is "channel", or "server" for one that admits to the server alone.
	Kind string `json:"kind"`
	// From is the name of whoever issued it.
	From string `json:"from"`
	// Room is the channel, absent on an invitation to the server.
	Room *invitedRoom `json:"room,omitempty"`
	// Member reports whether they are already in what it leads to.
	Member bool `json:"member"`
}

type invitedRoom struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Private bool   `json:"private"`
}

// redeemedInvitationResponse is an accepted invitation: the invitation, and
// what looking at it says.
type redeemedInvitationResponse struct {
	invitationResponse
	invitationView
}

// seenInvitation is an invitation somebody may use, and the channel it is for.
type seenInvitation struct {
	invitation invitations.Invitation
	room       *dbgen.Room
	member     bool
}

/*
lookAtInvitation reads what an invitation is for, or refuses it.

Beyond the invitation itself, its channel has to be one of this server's that
can still be joined, by somebody not banned from it. Somebody who has used it
already has to be still in: an invitation lets a person in once, so one who was
removed since is refused like anybody else.
*/
func (s *Server) lookAtInvitation(
	ctx context.Context,
	secret string,
	byCode bool,
	userID uuid.UUID,
	email string,
) (seenInvitation, error) {
	invitation, used, err := s.invitations.Look(ctx, secret, byCode, userID, email)
	if err != nil {
		return seenInvitation{}, err
	}
	seen := seenInvitation{invitation: invitation}
	if invitation.RoomID == nil {
		// Having an account here is being in.
		seen.member = userID != uuid.Nil()
		return seen, nil
	}

	room, err := s.queries.GetRoomByID(ctx, *invitation.RoomID)
	if errors.Is(err, pgx.ErrNoRows) {
		return seenInvitation{}, invitations.ErrNotUsable
	}
	if err != nil {
		return seenInvitation{}, err
	}
	if !s.rooms.Administrable(room) {
		return seenInvitation{}, invitations.ErrNotUsable
	}
	seen.room = &room
	seen.member, err = s.queries.IsRoomMember(ctx, dbgen.IsRoomMemberParams{RoomID: room.ID, UserID: userID})
	if err != nil {
		return seenInvitation{}, err
	}
	if seen.member {
		return seen, nil
	}
	if used || room.ArchivedAt != nil {
		return seenInvitation{}, invitations.ErrNotUsable
	}
	// Asked directly, not of the moderation service, which answers "not
	// banned" when it cannot tell.
	banned, err := s.queries.IsBannedFromChannel(ctx, dbgen.IsBannedFromChannelParams{
		RoomID: room.ID, UserID: userID,
	})
	if err != nil {
		return seenInvitation{}, err
	}
	if banned {
		return seenInvitation{}, invitations.ErrNotUsable
	}
	return seen, nil
}

// acceptInvitation uses an invitation somebody has looked at, and lets them into
// the channel it is for. Accepting one they have used already changes nothing.
func (s *Server) acceptInvitation(
	ctx context.Context, seen seenInvitation, userID uuid.UUID,
) (seenInvitation, error) {
	joined, err := s.redeemOn(ctx, s.db, seen.invitation, userID)
	switch {
	case errors.Is(err, invitations.ErrAlreadyUsed):
		// Still in, or looking would have refused; or let in this moment, by
		// the same press twice.
		seen.member = true
		return seen, err
	case err != nil:
		return seenInvitation{}, err
	}
	if joined != nil {
		s.rooms.Told(ctx, *joined)
	}
	seen.member = true
	return seen, nil
}

// redeemOn uses up an invitation and lets its person in, on the database or
// within a transaction. The event it returns, nil where nobody joined, is for
// Told once committed.
func (s *Server) redeemOn(
	ctx context.Context,
	on invitations.Beginner,
	invitation invitations.Invitation,
	userID uuid.UUID,
) (joined *dbgen.Event, err error) {
	err = s.invitations.Redeem(ctx, on, invitation, userID,
		func(ctx context.Context, queries *dbgen.Queries, roomID uuid.UUID) error {
			var err error
			joined, err = s.rooms.AddMemberByInvitationIn(ctx, queries, roomID, userID)
			return err
		})
	if errors.Is(err, rooms.ErrArchived) || errors.Is(err, rooms.ErrRoomNotFound) {
		err = invitations.ErrNotUsable
	}
	if err != nil {
		return nil, err
	}
	return joined, nil
}

// viewOf says what an invitation is for.
func (s *Server) viewOf(ctx context.Context, seen seenInvitation) invitationView {
	view := invitationView{Kind: "server", From: seen.invitation.CreatedBy, Member: seen.member}
	if seen.invitation.CreatorID != nil {
		if creator, err := s.queries.GetUserByID(ctx, *seen.invitation.CreatorID); err == nil {
			view.From = cmp.Or(creator.DisplayName, creator.Username)
		}
	}
	if seen.room != nil {
		view.Kind = "channel"
		view.Room = &invitedRoom{
			ID:      seen.room.ID.String(),
			Name:    seen.room.Name,
			Private: seen.room.Visibility != "public",
		}
	}
	return view
}

/*
tryInvitation looks at an invitation for somebody, within what their address may
guess, and counts it against that if the invitation does not work.

Every way of trying one shares the allowance, or one would be a way round the
other's. The limit is asked again before one that works is answered: of many
tried at the same moment, no more get an answer than if they had been tried one
after the other. With nothing left, one that works is refused like any other.
*/
func (s *Server) tryInvitation(
	c *echo.Context, secret string, byCode bool, userID uuid.UUID, email string,
) (seenInvitation, error) {
	// A code is short enough to guess at; a link is not. The limits differ by
	// an order of magnitude for that reason.
	bucket, limit := "redeem-link:", redeemLinkPerAddress
	if byCode {
		bucket, limit = "redeem-code:", redeemCodePerAddress
	}
	if err := withinRate(c, s.limiter.Check, bucket, limit); err != nil {
		return seenInvitation{}, err
	}
	seen, err := s.lookAtInvitation(c.Request().Context(), secret, byCode, userID, email)
	settle := s.limiter.Check
	switch {
	case errors.Is(err, invitations.ErrNotUsable):
		settle = s.limiter.Allow
	case err != nil:
		return seenInvitation{}, err
	}
	if limited := withinRate(c, settle, bucket, limit); limited != nil {
		return seenInvitation{}, limited
	}
	return seen, err
}

// readInvitationSecret reads the secret somebody sent.
func readInvitationSecret(c *echo.Context) (secret string, byCode bool, err error) {
	var request redeemInvitationRequest
	if err := c.Bind(&request); err != nil {
		return "", false, echo.NewHTTPError(http.StatusBadRequest, "the request body could not be read")
	}
	secret, byCode = request.secret()
	return secret, byCode, nil
}

// invitationRefusal gives every refusal of an invitation the same answer.
func invitationRefusal(err error) error {
	if errors.Is(err, invitations.ErrNotUsable) {
		return echo.NewHTTPError(http.StatusNotFound, "that invitation cannot be used")
	}
	return err
}

func emailOf(user dbgen.User) string {
	if user.Email == nil {
		return ""
	}
	return *user.Email
}

// handleLookAtInvitation says what an invitation is for, without accepting it,
// so that somebody sees where they are going before they press Join.
func (s *Server) handleLookAtInvitation(c *echo.Context) error {
	user, _ := currentUser(c)
	ctx := c.Request().Context()

	secret, byCode, err := readInvitationSecret(c)
	if err != nil {
		return err
	}
	seen, err := s.tryInvitation(c, secret, byCode, user.ID, emailOf(user))
	if err != nil {
		return invitationRefusal(err)
	}
	return c.JSON(http.StatusOK, s.viewOf(ctx, seen))
}

/*
handleRedeemInvitation accepts an invitation.

Every refusal is the same refusal. Expired, exhausted, revoked, bound to
somebody else and never existed all answer identically, because a response that
distinguished them would tell somebody guessing codes when they had guessed
right — which is most of the work of guessing one.

Accepting grants membership of the channel it names and nothing more. One to
the server names none, and grants only the account the person already has.
*/
func (s *Server) handleRedeemInvitation(c *echo.Context) error {
	user, _ := currentUser(c)
	ctx := c.Request().Context()

	secret, byCode, err := readInvitationSecret(c)
	if err != nil {
		return err
	}
	seen, err := s.tryInvitation(c, secret, byCode, user.ID, emailOf(user))
	if err == nil {
		seen, err = s.acceptInvitation(ctx, seen, user.ID)
	}
	switch {
	case errors.Is(err, invitations.ErrAlreadyUsed):
		// Not a refusal: they are in already, which is what they wanted.
	case err != nil:
		return invitationRefusal(err)
	default:
		s.recordInvitation(c, user, seen.invitation, audit.ActionInvitationAccepted)
	}

	return c.JSON(http.StatusOK, redeemedInvitationResponse{
		invitationResponse: s.invitationResponseOf(seen.invitation),
		invitationView:     s.viewOf(ctx, seen),
	})
}

/*
handleRevokeInvitation stops an invitation working.

For whoever could have made it: a channel's by those in it who may invite there,
and one to the server by those who may invite to it. To anybody else there is no
such invitation.
*/
func (s *Server) handleRevokeInvitation(c *echo.Context) error {
	user, _ := currentUser(c)

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "no such invitation")
	}

	ctx := c.Request().Context()

	invitation, err := s.invitations.Get(ctx, id)
	if err == nil {
		err = s.mayCancel(c, invitation, user.ID)
	}
	if err == nil {
		invitation, err = s.invitations.Revoke(ctx, id, user.ID)
	}
	if errors.Is(err, invitations.ErrNotUsable) {
		return echo.NewHTTPError(http.StatusNotFound, "no such invitation")
	}
	if err != nil {
		return err
	}

	s.recordInvitation(c, user, invitation, audit.ActionInvitationRevoked)

	return c.NoContent(http.StatusNoContent)
}

// mayCancel refuses an invitation that is not this person's to cancel, as one
// that does not exist.
func (s *Server) mayCancel(c *echo.Context, invitation invitations.Invitation, userID uuid.UUID) error {
	allowed := currentPermissions(c).AllowsServer(authz.PermUserInvite).Allowed
	if invitation.RoomID != nil {
		member, err := s.queries.IsRoomMember(c.Request().Context(),
			dbgen.IsRoomMemberParams{RoomID: *invitation.RoomID, UserID: userID})
		if err != nil {
			return err
		}
		allowed = member &&
			currentPermissions(c).AllowsChannel(authz.PermChannelInvite, *invitation.RoomID).Allowed
	}
	if !allowed {
		return invitations.ErrNotUsable
	}
	return nil
}

// handleListChannelInvitations lists what a channel has outstanding, for a
// member who may invite to it.
func (s *Server) handleListChannelInvitations(c *echo.Context) error {
	user, _ := currentUser(c)
	ctx := c.Request().Context()

	roomID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "no such room")
	}

	if _, err := s.rooms.RequireMembership(ctx, roomID, user.ID); err != nil {
		return roomError(err)
	}

	issued, err := s.invitations.ForRoom(ctx, roomID, 0)
	if err != nil {
		return err
	}

	return c.JSON(http.StatusOK, s.invitationResponsesOf(issued))
}

// handleListServerInvitations lists invitations to the server.
func (s *Server) handleListServerInvitations(c *echo.Context) error {
	issued, err := s.invitations.ForServer(c.Request().Context(), 0)
	if err != nil {
		return err
	}

	return c.JSON(http.StatusOK, s.invitationResponsesOf(issued))
}

func (s *Server) invitationResponsesOf(issued []invitations.Invitation) []invitationResponse {
	out := make([]invitationResponse, 0, len(issued))
	for _, invitation := range issued {
		out = append(out, s.invitationResponseOf(invitation))
	}
	return out
}

func (s *Server) invitationResponseOf(invitation invitations.Invitation) invitationResponse {
	response := invitationResponse{
		ID:        invitation.ID.String(),
		Token:     invitation.Token,
		Code:      invitation.Code,
		CreatedBy: invitation.CreatedBy,
		BoundTo:   invitation.BoundTo,
		MaxUses:   invitation.MaxUses,
		Uses:      invitation.Uses,
		Usable:    invitation.Usable(),

		MakerStopped: invitation.MakerStopped,

		CreatedAt: invitation.CreatedAt.UTC().Format(time.RFC3339),
	}

	if invitation.RoomID != nil {
		response.RoomID = invitation.RoomID.String()
	}
	if invitation.ExpiresAt != nil {
		response.ExpiresAt = invitation.ExpiresAt.UTC().Format(time.RFC3339)
	}
	if invitation.RevokedAt != nil {
		response.RevokedAt = invitation.RevokedAt.UTC().Format(time.RFC3339)
	}

	// The shareable link, built here so every client shares the same one and
	// none has to know how the path is spelled.
	if invitation.Token != "" {
		response.URL = s.canonicalURL("/invite/" + invitation.Token)
	}

	return response
}

/*
recordInvitation writes an audit entry, without the secret.

The identifier is recorded and the token is not. An audit log holding working
invitations would be a second place they leak from — and the log is exactly the
sort of thing exported, copied and read by people who were not meant to be able
to use what is in it.
*/
func (s *Server) recordInvitation(
	c *echo.Context,
	user dbgen.User,
	invitation invitations.Invitation,
	action audit.Action,
) {
	if s.audit == nil {
		return
	}

	detail := map[string]any{}
	if invitation.RoomID != nil {
		detail["room"] = invitation.RoomID.String()
	}
	if invitation.BoundTo != "" {
		detail["boundTo"] = invitation.BoundTo
	}
	if invitation.MaxUses != nil {
		detail["maxUses"] = *invitation.MaxUses
	}
	if invitation.ExpiresAt != nil {
		detail["expiresAt"] = invitation.ExpiresAt.UTC().Format(time.RFC3339)
	}

	if err := s.audit.Record(c.Request().Context(), audit.Entry{
		ActorID:    &user.ID,
		ActorLabel: user.Username,
		Action:     action,
		TargetKind: "invitation",
		TargetID:   invitation.ID.String(),
		SourceIP:   requestIP(c),
		UserAgent:  c.Request().UserAgent(),
		Detail:     detail,
	}); err != nil {
		s.log.Error("cannot record an invitation action",
			"action", action, "invitationId", invitation.ID, "error", err)
	}
}
