package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"strconv"
	"time"
	"uuid"

	"github.com/labstack/echo/v5"

	"github.com/AnoRebel/baraza/server/internal/audit"
	"github.com/AnoRebel/baraza/server/internal/cache"
	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/federation"
	"github.com/AnoRebel/baraza/server/internal/identity"
)

// Sign-in limits.
//
// Per account and per source address, because either alone is evadable: an
// attacker with many addresses would defeat a per-address limit, and one
// spraying a common password across many accounts would defeat a per-account
// limit.
var (
	signInPerAccount = cache.RateLimit{
		Attempts:     8,
		Window:       15 * time.Minute,
		LockoutAfter: 15 * time.Minute,
	}
	// Only what fails: people at a meeting share an address.
	signInPerAddress = cache.RateLimit{
		Attempts:     30,
		Window:       15 * time.Minute,
		LockoutAfter: 5 * time.Minute,
	}
	// Whatever comes of them, so that one address cannot fill the line in which
	// everybody's passwords wait to be checked. No lockout: it ends with the
	// window.
	anySignInPerAddress = cache.RateLimit{
		Attempts: 300,
		Window:   15 * time.Minute,
	}
	// Without an invitation that works. With one, the invitation's own limits
	// decide: people at a meeting share an address.
	registrationPerAddress = cache.RateLimit{
		Attempts: 5,
		Window:   time.Hour,
	}
	// Whatever they hold, or one invitation without an end would let one
	// address fill the account table.
	anyRegistrationPerAddress = cache.RateLimit{
		Attempts: 200,
		Window:   time.Hour,
	}
)

type signInRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type registerRequest struct {
	Username    string `json:"username"`
	Email       string `json:"email"`
	Password    string `json:"password"`
	DisplayName string `json:"displayName"`
	// Invitation is the code or token somebody was given. Needed under a policy
	// that requires one, and accepted under every other that admits them.
	Invitation string `json:"invitation,omitempty"`
}

// userResponse is the public shape of an account.
//
// Deliberately narrow: it carries no email, no suspension detail and nothing
// else that is not the requester's business.
type userResponse struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	// Address is the federated form, user@server, which stays unambiguous once
	// servers exchange messages.
	Address string `json:"address"`
	// Guest marks somebody let into one call without an account.
	Guest bool `json:"guest,omitempty"`
	/*
		FormerAddresses are the addresses this person had before changing their
		username, newest first — only ever told to the person themselves.

		Their old messages carry the address they were sent under, signed and
		unchangeable, and a client comparing only the current address would
		decide none of them were theirs: no edit, no delete.
	*/
	FormerAddresses []string `json:"formerAddresses,omitempty"`
}

func (s *Server) userResponse(user dbgen.User) userResponse {
	return userResponse{
		ID:          user.ID.String(),
		Username:    user.Username,
		DisplayName: user.DisplayName,
		Address:     user.Username + "@" + s.serverName(),
		Guest:       user.GuestCall != nil,
	}
}

/*
serverName is the host part of federated addresses.

The name events are signed with, and nothing else. It used to be the canonical
address as configured, scheme and port included, while every event named its
sender by host alone — so a server configured as https://chat.example told
each person they were amina@https://chat.example, and the client, comparing
that against amina@chat.example on the messages, decided none of them were
hers: no edit, no delete, and an offer to block herself.
*/
func (s *Server) serverName() string {
	if s.rooms != nil {
		return s.rooms.ServerName()
	}
	if host, err := federation.Host(s.config.CanonicalAddress); err == nil {
		return host
	}
	return "localhost"
}

func (s *Server) handleRegister(c *echo.Context) error {
	ctx := c.Request().Context()
	// Registration is rate limited per address so the account table cannot be
	// filled by one caller.
	uninvited := func() error {
		return withinRate(c, s.limiter.Allow, "register:", registrationPerAddress)
	}

	var request registerRequest
	if err := c.Bind(&request); err != nil {
		if limited := uninvited(); limited != nil {
			return limited
		}
		return echo.NewHTTPError(http.StatusBadRequest, "the request body could not be read")
	}

	// The operator's policy, checked before anything is created. Existing
	// accounts are untouched by a policy change; this governs making one.
	needsInvitation, refused := s.mayRegister(ctx, request.Email)
	var invited *seenInvitation
	if refused == nil {
		invited, refused = s.invitationFor(c, request.Invitation, request.Email, needsInvitation)
	}
	// Before any refusal, so that one at the limit says nothing else.
	if invited == nil {
		if err := uninvited(); err != nil {
			return err
		}
	}
	if refused != nil {
		return policyRefusal(c, refused)
	}
	if err := withinRate(c, s.limiter.Allow, "register-any:", anyRegistrationPerAddress); err != nil {
		return err
	}

	// A server at its limit refuses cleanly rather than part way through.
	if err := s.withinUserLimit(ctx); err != nil {
		return err
	}

	user, err := s.createAccount(c, identity.NewUser{
		Username:    request.Username,
		Email:       request.Email,
		Password:    request.Password,
		DisplayName: request.DisplayName,
	}, invited, needsInvitation, nil, uninvited)
	if err != nil {
		return policyRefusal(c, err)
	}

	// Recorded before the response, so an account never exists without the
	// record of its creation.
	if err := s.audit.Record(ctx, audit.Entry{
		ActorID:    &user.ID,
		ActorLabel: user.Username,
		Action:     audit.ActionUserCreated,
		TargetKind: "user",
		TargetID:   user.ID.String(),
		SourceIP:   requestIP(c),
		UserAgent:  c.Request().UserAgent(),
	}); err != nil {
		return err
	}

	return c.JSON(http.StatusCreated, s.userResponse(user))
}

// registrationError maps a registration failure to a response.
//
// Unlike authentication, registration may say that a name is taken: the person
// is choosing their own name and cannot proceed without knowing.
func registrationError(err error) error {
	switch {
	case errors.Is(err, identity.ErrUsernameTaken):
		return echo.NewHTTPError(http.StatusConflict, "that username is already taken")
	case errors.Is(err, identity.ErrEmailTaken):
		return echo.NewHTTPError(http.StatusConflict, "that email address is already registered")
	case errors.Is(err, identity.ErrInvalidEmail):
		return echo.NewHTTPError(http.StatusBadRequest, "that does not look like an email address")
	case errors.Is(err, identity.ErrInvalidUsername),
		errors.Is(err, identity.ErrInvalidDisplayName),
		errors.Is(err, identity.ErrWeakPassword):
		return echo.NewHTTPError(http.StatusBadRequest, err.Error())
	default:
		return err
	}
}

/*
checkPassword asks whether a password is the right one for an account, and is
the one way any sign-in asks: with the limits for the account and for the
address, and a record of every failure.

It answers identity.ErrAuthenticationFailed for one that is not, and says
whether the account owes a second factor. Nobody is signed in by it.
*/
func (s *Server) checkPassword(c *echo.Context, username, password string) (user dbgen.User, owed bool, err error) {
	ctx := c.Request().Context()
	address := requestIP(c)
	refused := func(err error) (dbgen.User, bool, error) { return dbgen.User{}, false, err }

	/*
		Two limits for the address. What it may send at all is counted before
		anything is done for it. What it may get wrong is asked before the
		password is checked, and again once it has been: a wrong one is counted
		then, and a right one is refused if others sent at the same moment have
		used up the limit.
	*/
	limited := func(err error) error {
		if isRateLimited(err) {
			s.recordRateLimited(ctx, c, username, address)
		}
		return err
	}
	if err := limited(withinRate(c, s.countAnyway, "signin:any:", anySignInPerAddress)); err != nil {
		return refused(err)
	}
	atAddress := func(ask askLimit) error {
		return limited(withinRate(c, ask, "signin:address:", signInPerAddress))
	}
	if err := atAddress(s.limiter.Check); err != nil {
		return refused(err)
	}

	// By the account and not by what was typed: a username and an email address
	// share one count. A name nobody has is counted alike, normalised so that
	// varying its case gives no fresh allowance.
	accountKey := "signin:name:" + identity.NormaliseUsername(username)
	id, found, err := s.identity.SignsInAs(ctx, username)
	if err != nil {
		return refused(err)
	}
	if found {
		accountKey = "signin:account:" + id.String()
	}
	decision, err := s.limiter.Allow(ctx, accountKey, signInPerAccount)
	if err != nil {
		return refused(err)
	}
	if !decision.Allowed {
		return refused(limited(retryAfter(c, decision.RetryAfter)))
	}

	/*
		The password, and nothing more yet.

		Verified without issuing a session, because an account with a second
		factor has not finished signing in: a session that existed before the
		second factor was proved would be one somebody could use, and every
		route would then have to know that this particular session is not
		finished. The session is issued below, once there is nothing left to
		ask.

		The address is asked about again as the password's turn comes: others
		may have used up its limit while this one waited in the line.
	*/
	user, err = s.identity.VerifyPasswordOnly(ctx, identity.Credentials{
		Username: username, Password: password,
		InTurn: func() error {
			return withinRate(c, s.limiter.Check, "signin:address:", signInPerAddress)
		},
	})
	if err != nil {
		if !errors.Is(err, identity.ErrAuthenticationFailed) {
			return refused(limited(err))
		}
		if err := atAddress(s.countAnyway); err != nil {
			return refused(err)
		}

		// The attempted identifier is recorded, not the password.
		if recordErr := s.audit.Record(ctx, audit.Entry{
			ActorLabel: username,
			Action:     audit.ActionSignInFailed,
			SourceIP:   address,
			UserAgent:  c.Request().UserAgent(),
		}); recordErr != nil {
			return refused(recordErr)
		}

		return refused(identity.ErrAuthenticationFailed)
	}

	if err := atAddress(s.limiter.Check); err != nil {
		return refused(err)
	}

	/*
		A second factor, where the account has one.

		Asked after the password rather than instead of it, and the response
		says only that something more is needed — not what, and not whose
		account it belongs to beyond what the caller already typed.
	*/
	owed, err = s.secondFactorOwed(ctx, user.ID)
	if err != nil {
		return refused(err)
	}

	// One not finished yet is counted too. Each allows some codes to be tried,
	// so without that there would be no end to them.
	if owed {
		if err := atAddress(s.countAnyway); err != nil {
			return refused(err)
		}
	}

	// A right password clears the account's count, so earlier failures do
	// not count against someone who then signs in correctly.
	if err := s.limiter.Reset(ctx, accountKey); err != nil {
		return refused(err)
	}
	return user, owed, nil
}

func (s *Server) handleSignIn(c *echo.Context) error {
	ctx := c.Request().Context()
	address := requestIP(c)

	var request signInRequest
	if err := c.Bind(&request); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "the request body could not be read")
	}

	user, owed, err := s.checkPassword(c, request.Username, request.Password)
	if errors.Is(err, identity.ErrAuthenticationFailed) {
		return echo.NewHTTPError(http.StatusUnauthorized, "the username or password is incorrect")
	}
	if err != nil {
		return err
	}

	if owed {
		pending, err := s.secondFactor.Begin(ctx, user.ID, c.Request().UserAgent(), address)
		if err != nil {
			return err
		}

		/*
			What they can actually answer with.

			Asking somebody for six digits when what they have is a passkey is
			asking for something they cannot produce, and the only clue would be
			that nothing they try works.
		*/
		offers, err := s.secondFactor.Available(ctx, user.ID)
		if err != nil {
			return err
		}

		return c.JSON(http.StatusOK, map[string]any{
			"secondFactorRequired": true,
			"ticket":               pending.Ticket,
			"expiresAt":            pending.ExpiresAt,
			"methods": map[string]any{
				"code":    offers.Code,
				"passkey": offers.Passkey,
				"email":   offers.Email,
			},
			// So a client can warn somebody who is nearly out of recovery
			// codes before they need one rather than after.
			"recoveryCodesLeft": pending.RecoveryCodesLeft,
		})
	}

	session, err := s.identity.StartSession(ctx, user.ID,
		identity.DeviceContext{UserAgent: c.Request().UserAgent(), IPAddress: address},
		s.config.SessionLifetime)
	if err != nil {
		return err
	}

	if err := s.audit.Record(ctx, audit.Entry{
		ActorID:    &user.ID,
		ActorLabel: user.Username,
		Action:     audit.ActionSignInSucceeded,
		SourceIP:   address,
		UserAgent:  c.Request().UserAgent(),
	}); err != nil {
		return err
	}

	setSessionCookie(c, session.Token, s.config.SecureCookies,
		int(time.Until(session.Record.ExpiresAt).Seconds()))

	return c.JSON(http.StatusOK, map[string]any{
		"user": s.userResponse(user),
		// The token is also returned in the body for clients that cannot use
		// cookies, such as the desktop application.
		"token":     session.Token,
		"expiresAt": session.Record.ExpiresAt,
	})
}

func (s *Server) recordRateLimited(ctx context.Context, c *echo.Context, username string, address netip.Addr) {
	// Failure to record a rate-limit event is logged but does not change the
	// outcome: the caller is being refused either way, and returning a
	// different error would tell them something about the server's state.
	if err := s.audit.Record(ctx, audit.Entry{
		ActorLabel: username,
		Action:     audit.ActionRateLimited,
		SourceIP:   address,
		UserAgent:  c.Request().UserAgent(),
	}); err != nil {
		s.log.Error("rate limit event not recorded", "error", err)
	}
}

// askLimit is a limiter's Allow, which counts, or its Check, which does not.
type askLimit func(ctx context.Context, key string, limit cache.RateLimit) (cache.Decision, error)

// withinRate asks a limit about the address a request came from. One with no
// address is not limited.
func withinRate(
	c *echo.Context,
	ask askLimit,
	bucket string,
	limit cache.RateLimit,
) error {
	address := requestIP(c)
	if !address.IsValid() {
		return nil
	}
	decision, err := ask(c.Request().Context(), bucket+address.String(), limit)
	if err != nil {
		return err
	}
	if !decision.Allowed {
		return retryAfter(c, decision.RetryAfter)
	}
	return nil
}

// countAnyway is the limiter's Allow for what has to count even where nobody
// waits for the answer any more: a limiter shared by several servers does
// nothing for a request that was given up.
func (s *Server) countAnyway(ctx context.Context, key string, limit cache.RateLimit) (cache.Decision, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return s.limiter.Allow(ctx, key, limit)
}

// isRateLimited reports a refusal that retryAfter made.
func isRateLimited(err error) bool {
	var refusal *echo.HTTPError
	return errors.As(err, &refusal) && refusal.Code == http.StatusTooManyRequests
}

// retryAfter refuses a request and says when to try again.
func retryAfter(c *echo.Context, wait time.Duration) error {
	seconds := int(wait.Seconds())
	if seconds < 1 {
		seconds = 1
	}
	c.Response().Header().Set("Retry-After", strconv.Itoa(seconds))
	return echo.NewHTTPError(http.StatusTooManyRequests, "too many attempts; try again later")
}

func (s *Server) handleSignOut(c *echo.Context) error {
	ctx := c.Request().Context()
	user, _ := currentUser(c)
	session, ok := currentSession(c)
	if !ok {
		return echo.NewHTTPError(http.StatusUnauthorized, "authentication is required")
	}

	if err := s.identity.RevokeSession(ctx, user.ID, session.ID); err != nil {
		return err
	}
	s.closeEnded(ctx, user.ID)

	if err := s.audit.Record(ctx, audit.Entry{
		ActorID:    &user.ID,
		ActorLabel: user.Username,
		Action:     audit.ActionSignedOut,
		SourceIP:   requestIP(c),
		UserAgent:  c.Request().UserAgent(),
	}); err != nil {
		return err
	}

	clearSessionCookie(c, s.config.SecureCookies)
	return c.NoContent(http.StatusNoContent)
}

func (s *Server) handleCurrentUser(c *echo.Context) error {
	user, ok := currentUser(c)
	if !ok {
		return echo.NewHTTPError(http.StatusUnauthorized, "authentication is required")
	}
	response := s.userResponse(user)
	former, err := s.formerAddresses(c.Request().Context(), user.ID)
	if err != nil {
		return err
	}
	response.FormerAddresses = former
	return c.JSON(http.StatusOK, response)
}

type sessionResponse struct {
	ID         string    `json:"id"`
	UserAgent  string    `json:"userAgent"`
	IPAddress  string    `json:"ipAddress,omitempty"`
	CreatedAt  time.Time `json:"createdAt"`
	LastSeenAt time.Time `json:"lastSeenAt"`
	ExpiresAt  time.Time `json:"expiresAt"`
	// Current marks the session the request was made with, so a person can
	// tell which one they are about to end.
	Current bool `json:"current"`
}

func (s *Server) handleListSessions(c *echo.Context) error {
	user, _ := currentUser(c)
	current, _ := currentSession(c)

	sessions, err := s.identity.ListSessions(c.Request().Context(), user.ID)
	if err != nil {
		return err
	}

	response := make([]sessionResponse, 0, len(sessions))
	for _, session := range sessions {
		entry := sessionResponse{
			ID:         session.ID.String(),
			UserAgent:  session.UserAgent,
			CreatedAt:  session.CreatedAt,
			LastSeenAt: session.LastSeenAt,
			ExpiresAt:  session.ExpiresAt,
			Current:    session.ID == current.ID,
		}
		if session.IpAddress != nil {
			entry.IPAddress = session.IpAddress.String()
		}
		response = append(response, entry)
	}

	return c.JSON(http.StatusOK, response)
}

func (s *Server) handleRevokeSession(c *echo.Context) error {
	ctx := c.Request().Context()
	user, _ := currentUser(c)

	sessionID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "that is not a valid session identifier")
	}

	if err := s.identity.RevokeSession(ctx, user.ID, sessionID); err != nil {
		return err
	}
	s.closeEnded(ctx, user.ID)

	if err := s.audit.Record(ctx, audit.Entry{
		ActorID:    &user.ID,
		ActorLabel: user.Username,
		Action:     audit.ActionSessionRevoked,
		TargetKind: "session",
		TargetID:   sessionID.String(),
		SourceIP:   requestIP(c),
		UserAgent:  c.Request().UserAgent(),
	}); err != nil {
		return err
	}

	return c.NoContent(http.StatusNoContent)
}
