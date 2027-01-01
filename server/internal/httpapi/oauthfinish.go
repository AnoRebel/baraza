package httpapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/labstack/echo/v5"

	"github.com/AnoRebel/baraza/server/internal/audit"
	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/identity"
	"github.com/AnoRebel/baraza/server/internal/invitations"
	"github.com/AnoRebel/baraza/server/internal/oauth"
)

/*
outcomeLifetime is how long a sign-in the provider has answered waits to be
collected.

The client is already navigating back when this is written, so the wait is
measured in seconds rather than minutes.
*/
const outcomeLifetime = 2 * time.Minute

// questionLifetime is how long somebody has to answer what they are asked, such
// as the password of the account to connect to, however often they get it wrong.
const questionLifetime = 10 * time.Minute

// What is kept between the callback and the finish. The first is what the
// provider said, of which nothing is decided yet, and the second is the same
// once it has led to a question.
const (
	outcomeAnswered = "answered"
	outcomeAsked    = "asked"
	outcomeDeclined = "declined"
	outcomeExpired  = "expired"
	outcomeFailed   = "failed"
	outcomeAttached = "already-attached"
)

// parkedDetail is the JSON shape stored beside the status.
type parkedDetail struct {
	RedirectTo string `json:"redirectTo,omitempty"`
	// BeganBy is the account that is adding a provider, or empty for somebody
	// signing in.
	BeganBy  string         `json:"beganBy,omitempty"`
	Identity oauth.Identity `json:"identity"`
	// Separate is set once somebody has said that they want an account of their
	// own, and not the one with the same email address.
	Separate bool `json:"separate,omitempty"`
}

/*
finishAtClient keeps an outcome for whoever began the sign-in, and sends the
browser to where they are.

For a browser that is the application, with the handle in the URL fragment
rather than the query string. A fragment is never sent to the server, never
written to a proxy log and not included in a referer, so the one part of this
that is worth intercepting travels in the one part that stays in the browser.

For an installed application it is the port it listens at on this same machine,
with the handle as a code. A program cannot see a fragment.
*/
func (s *Server) finishAtClient(
	c *echo.Context, began dbgen.OauthAuthorization, status string, detail parkedDetail,
) error {
	handle, err := s.parkOutcome(c.Request().Context(), began.CollectorHash, status, detail)
	if err != nil {
		return err
	}
	if began.AppPort != nil {
		return c.Redirect(http.StatusFound,
			"http://127.0.0.1:"+strconv.Itoa(int(*began.AppPort))+"/?code="+url.QueryEscape(handle))
	}
	return c.Redirect(http.StatusFound, "/signin#oauth="+url.QueryEscape(handle))
}

// tellExpired tells this browser, and nobody else, that there is no such
// sign-in any more.
func (s *Server) tellExpired(c *echo.Context) error {
	secret, err := randomHandle()
	if err != nil {
		return err
	}
	if err := s.giveSignInCookie(c, secret); err != nil {
		return err
	}
	return s.finishAtClient(c, dbgen.OauthAuthorization{CollectorHash: hashHandle(secret)},
		outcomeExpired, parkedDetail{})
}

// parkOutcome keeps an outcome and returns the handle it is collected by.
func (s *Server) parkOutcome(
	ctx context.Context, collector []byte, status string, detail parkedDetail,
) (string, error) {
	handle, err := randomHandle()
	if err != nil {
		return "", err
	}
	encoded, err := json.Marshal(detail)
	if err != nil {
		return "", fmt.Errorf("encode the outcome: %w", err)
	}
	if _, err := s.queries.ParkOAuthOutcome(ctx, dbgen.ParkOAuthOutcomeParams{
		ID:            uuid.New(),
		HandleHash:    hashHandle(handle),
		Status:        status,
		Detail:        encoded,
		ExpiresAt:     time.Now().Add(outcomeLifetime),
		CollectorHash: collector,
	}); err != nil {
		return "", fmt.Errorf("park the outcome: %w", err)
	}
	return handle, nil
}

// oauthFinishRequest is the client collecting what the provider answered.
type oauthFinishRequest struct {
	// Handle is what the callback sent the client back with.
	Handle string `json:"handle"`
	// Verifier is the secret an installed application began the sign-in with. A
	// browser sends its own in a cookie.
	Verifier string `json:"verifier,omitempty"`
	// Accept is the answer to a link offer. Left out, the offer is made.
	Accept *bool `json:"accept,omitempty"`
	// Password proves the person holds the account a link was offered for. A
	// verified email at a provider says nothing about that.
	Password string `json:"password,omitempty"`
	// Username and DisplayName are what somebody chose for a new account.
	Username    string `json:"username,omitempty"`
	DisplayName string `json:"displayName,omitempty"`
}

// oauthAnswer is what a finish tells the client.
type oauthAnswer struct {
	// Question is set when the answer is one, which the same client may reply
	// to with the same handle.
	Question bool
	Body     map[string]any
}

// said is an answer that is its status and nothing else.
func said(status string, detail parkedDetail) oauthAnswer {
	return oauthAnswer{Body: map[string]any{"status": status, "redirectTo": detail.RedirectTo}}
}

func asked(question oauth.Outcome, detail parkedDetail) oauthAnswer {
	answer := said(string(question), detail)
	answer.Question = true
	return answer
}

/*
handleOAuthFinish collects a sign-in and acts on it.

Only for the client that began it, which shows so by the secret it has kept.
This is where everything is decided: whose account it is, whether there is
something to ask first, and who is signed in — which is whoever is here now, at
this address and on this device.
*/
func (s *Server) handleOAuthFinish(c *echo.Context) error {
	if s.oauth == nil || !s.oauth.Enabled() {
		return echo.NewHTTPError(http.StatusNotFound, "this server does not sign people in through other services")
	}

	ctx := c.Request().Context()

	var request oauthFinishRequest
	if err := c.Bind(&request); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "the request body could not be read")
	}
	if request.Handle == "" {
		return echo.NewHTTPError(http.StatusBadRequest, "this sign-in cannot be completed")
	}

	held, cookies := s.signInSecrets(c)
	if request.Verifier != "" {
		held = append(held, hashHandle(request.Verifier))
	}
	parked, err := s.queries.CollectOAuthOutcome(ctx, dbgen.CollectOAuthOutcomeParams{
		HandleHash: hashHandle(request.Handle), Held: held,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		// Unknown, already collected, expired and begun by somebody else are one
		// refusal, for the same reason authentication failures are one refusal.
		// An application can tell it from a refusal of something it sent.
		return c.JSON(http.StatusBadRequest, map[string]string{
			"code": "sign_in_unknown", "message": "this sign-in has already been completed, or has expired",
		})
	}
	if err != nil {
		return err
	}

	var detail parkedDetail
	if err := json.Unmarshal(parked.Detail, &detail); err != nil {
		return fmt.Errorf("decode the outcome: %w", err)
	}

	answer, err := s.actOnOutcome(c, request, parked.Status, &detail)
	if err != nil || answer.Question {
		// Kept for another try: a password may have been mistyped, or a limit
		// reached. Nobody begins again at the provider for that.
		if parkErr := s.parkAgain(ctx, parked, detail, answer.Question); parkErr != nil {
			return errors.Join(err, parkErr)
		}
	}
	if err != nil {
		return policyRefusal(c, err)
	}
	if !answer.Question {
		for i, name := range cookies {
			if bytes.Equal(held[i], parked.CollectorHash) {
				s.setSignInCookie(c, name, "", -1)
			}
		}
	}
	return c.JSON(http.StatusOK, answer.Body)
}

/*
parkAgain puts back what was collected, under the same handle and for the same
client.

For as long as it had, so that trying again gives no more time; only the first
question gives the time there is to answer it. Done even if the request was
given up, or whoever sent it would find nothing left.
*/
func (s *Server) parkAgain(
	ctx context.Context, parked dbgen.OauthOutcome, detail parkedDetail, question bool,
) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	if question && parked.Status == outcomeAnswered {
		parked.Status, parked.ExpiresAt = outcomeAsked, time.Now().Add(questionLifetime)
	}
	encoded, err := json.Marshal(detail)
	if err != nil {
		return fmt.Errorf("encode the outcome: %w", err)
	}
	if !parked.ExpiresAt.After(time.Now()) {
		return nil
	}
	if _, err := s.queries.ParkOAuthOutcome(ctx, dbgen.ParkOAuthOutcomeParams{
		ID: parked.ID, HandleHash: parked.HandleHash, CollectorHash: parked.CollectorHash,
		Status: parked.Status, Detail: encoded, ExpiresAt: parked.ExpiresAt,
	}); err != nil {
		return fmt.Errorf("park the outcome again: %w", err)
	}
	return nil
}

func (s *Server) actOnOutcome(
	c *echo.Context, request oauthFinishRequest, status string, detail *parkedDetail,
) (oauthAnswer, error) {
	switch status {
	case outcomeAnswered, outcomeAsked:
	case outcomeDeclined, outcomeExpired, outcomeFailed:
		return said(status, *detail), nil
	default:
		return oauthAnswer{}, echo.NewHTTPError(http.StatusBadRequest, "this sign-in cannot be completed")
	}

	ctx := c.Request().Context()
	completed := oauth.Completed{Identity: detail.Identity}
	if detail.BeganBy != "" {
		// Added to the account that began, while that account is the one signed
		// in here. For anybody else there is nothing to finish.
		user, ok := currentUser(c)
		if _, person := currentSession(c); !ok || !person || user.ID.String() != detail.BeganBy {
			return said(outcomeExpired, *detail), nil
		}
		completed.UserID = &user.ID
	}

	resolution, err := s.oauth.Resolve(ctx, s.queries, completed)
	if errors.Is(err, oauth.ErrIdentityBelongsToAnother) || isUniqueViolation(err) {
		return said(outcomeAttached, *detail), nil
	}
	if err != nil {
		return oauthAnswer{}, err
	}

	switch {
	case resolution.Outcome == oauth.OutcomeSignedIn, resolution.Outcome == oauth.OutcomeLinked:
		return s.signInCollector(c, resolution.User, *detail, resolution.Outcome)

	case resolution.Outcome == oauth.OutcomeLinkOffered && !detail.Separate:
		switch {
		case request.Accept == nil:
			return asked(oauth.OutcomeLinkOffered, *detail), nil
		case *request.Accept:
			return s.finishLink(c, request.Password, resolution.LinkTo, *detail)
		}
		// Declining is a real answer: the person wants a separate account, not
		// the one that happens to share their address.
		detail.Separate = true
	}
	return s.createAccountFromIdentity(c, request, *detail)
}

/*
finishLink attaches a provider identity to an existing account.

The password is the point. A verified email at a provider says the person
controls that address; it does not say they hold the account here that uses it.
Requiring the password means the link is made by somebody who can already sign
in — which makes this a convenience, as it should be, rather than a way in.

It is asked for through the ordinary sign-in, with its limits, its suspension
check, its record and its single indistinguishable failure. A separate check
here would be a second front door with different locks on it.
*/
func (s *Server) finishLink(
	c *echo.Context, password string, account dbgen.User, detail parkedDetail,
) (oauthAnswer, error) {
	user, _, err := s.checkPassword(c, account.Username, password)
	if errors.Is(err, identity.ErrAuthenticationFailed) {
		return oauthAnswer{}, echo.NewHTTPError(http.StatusUnauthorized, "the password is incorrect")
	}
	if err != nil {
		return oauthAnswer{}, err
	}

	if _, err := s.oauth.Attach(c.Request().Context(), s.queries, user.ID, detail.Identity); isUniqueViolation(err) {
		return said(outcomeAttached, detail), nil
	} else if err != nil {
		return oauthAnswer{}, err
	}
	return s.signInCollector(c, user, detail, oauth.OutcomeLinked)
}

// signInCollector signs somebody in to an account they already have.
func (s *Server) signInCollector(
	c *echo.Context, user dbgen.User, detail parkedDetail, outcome oauth.Outcome,
) (oauthAnswer, error) {
	entry := audit.Entry{
		ActorLabel: user.Username,
		Action:     audit.ActionSignInFailed,
		SourceIP:   requestIP(c),
		UserAgent:  c.Request().UserAgent(),
	}
	// Looked at now and not when the provider answered: it may have been
	// suspended between the two.
	suspended := identity.IsSuspended(user)
	if !suspended {
		entry.ActorID, entry.Action = &user.ID, audit.ActionSignInSucceeded
	}
	if err := s.audit.Record(c.Request().Context(), entry); err != nil {
		return oauthAnswer{}, err
	}
	if suspended {
		return said(outcomeFailed, detail), nil
	}
	return s.issueSession(c, user, detail, outcome)
}

/*
invitationFrom reads the invitation out of the page a sign-in came from, or "".

Only its path: whatever a link was shared through may have added to it. And
only a link's secret: a short code is for typing in, and no link carries one.
*/
func invitationFrom(page string) string {
	secret, found := strings.CutPrefix(page, "/invite/")
	if end := strings.IndexAny(secret, "/?#"); end >= 0 {
		secret = secret[:end]
	}
	if !found || invitations.IsCode(secret) {
		return ""
	}
	return secret
}

func (s *Server) createAccountFromIdentity(
	c *echo.Context, request oauthFinishRequest, detail parkedDetail,
) (oauthAnswer, error) {
	ctx := c.Request().Context()

	// The operator's policy governs this as it governs any other registration:
	// signing in through a provider is a way of proving who you are, not a way
	// past who may join.
	needsInvitation, err := s.mayRegister(ctx, detail.Identity.Email)
	if err != nil {
		return oauthAnswer{}, err
	}

	/*
		The email is carried onto the account, and compared with who an
		invitation is for, only when the provider verified it.

		An unverified address would otherwise arrive here as a verified one by
		another route: the account is created with it, and the next sign-in
		finds a matching address on an account with no password.
	*/
	email := ""
	if detail.Identity.EmailVerified {
		email = detail.Identity.Email
	}

	// Somebody who came from an invitation's link is on their way back to it,
	// which is how this knows they hold one.
	invited, err := s.invitationFor(c, invitationFrom(detail.RedirectTo), email, needsInvitation)
	if err != nil {
		return oauthAnswer{}, err
	}

	// The provider's name for them where it is free, and otherwise they are
	// asked for one.
	username := request.Username
	if username == "" {
		suggested, err := s.usernameAvailable(ctx, dbgen.User{}, detail.Identity.Username)
		if err != nil {
			return oauthAnswer{}, err
		}
		if !suggested.Available {
			return asked(oauth.OutcomeNewAccount, detail), nil
		}
		username = suggested.Username
	}

	if err := withinRate(c, s.limiter.Allow, "register-any:", anyRegistrationPerAddress); err != nil {
		return oauthAnswer{}, err
	}
	if err := s.withinUserLimit(ctx); err != nil {
		return oauthAnswer{}, err
	}
	// The address stays with the account that has it.
	if detail.Separate {
		email = ""
	}

	displayName := request.DisplayName
	// The provider's name only where it would be accepted from a person: a
	// provider's idea of a name is not ours, and refusing the account over a
	// name nobody here typed would be refusing it for nothing.
	if displayName == "" && identity.ValidateDisplayName(detail.Identity.DisplayName) == nil {
		displayName = detail.Identity.DisplayName
	}

	user, err := s.createAccount(c, identity.NewUser{
		Username:    username,
		Email:       email,
		DisplayName: displayName,
		// Set in the same breath as the address itself, and by the same
		// condition, so the account cannot end up holding an address it is not
		// marked as having proved.
		EmailVerified: email != "",
	}, invited, needsInvitation, func(ctx context.Context, queries *dbgen.Queries, user dbgen.User) error {
		_, err := s.oauth.Attach(ctx, queries, user.ID, detail.Identity)
		return err
	}, nil)
	if err != nil {
		return oauthAnswer{}, err
	}

	if err := s.audit.Record(ctx, audit.Entry{
		ActorID:    &user.ID,
		ActorLabel: user.Username,
		Action:     audit.ActionUserCreated,
		TargetKind: "user",
		TargetID:   user.ID.String(),
		SourceIP:   requestIP(c),
		UserAgent:  c.Request().UserAgent(),
	}); err != nil {
		return oauthAnswer{}, err
	}

	return s.issueSession(c, user, detail, oauth.OutcomeSignedIn)
}

// issueSession signs in whoever sent this request, in the shape every sign-in
// answers in.
func (s *Server) issueSession(
	c *echo.Context, user dbgen.User, detail parkedDetail, outcome oauth.Outcome,
) (oauthAnswer, error) {
	session, err := s.identity.StartSession(c.Request().Context(), user.ID,
		identity.DeviceContext{UserAgent: c.Request().UserAgent(), IPAddress: requestIP(c)},
		s.config.SessionLifetime)
	if err != nil {
		return oauthAnswer{}, err
	}

	setSessionCookie(c, session.Token, s.config.SecureCookies,
		int(time.Until(session.Record.ExpiresAt).Seconds()))

	return oauthAnswer{Body: map[string]any{
		"status": outcome,
		"user":   s.userResponse(user),
		// Returned in the body as well as the cookie, for clients that cannot
		// use cookies — which is what the desktop application is.
		"token":      session.Token,
		"expiresAt":  session.Record.ExpiresAt,
		"redirectTo": detail.RedirectTo,
	}}, nil
}

// sweepOAuth removes authorizations and outcomes nobody came back for.
func (s *Server) sweepOAuth(ctx context.Context) {
	if s.oauth == nil || !s.oauth.Enabled() {
		return
	}
	if _, err := s.oauth.SweepExpired(ctx); err != nil {
		s.log.Warn("sweeping expired sign-in authorizations", "error", err)
	}
	if _, err := s.queries.DeleteExpiredOAuthOutcomes(ctx); err != nil {
		s.log.Warn("sweeping expired sign-in outcomes", "error", err)
	}
}

// sweepSecondFactors removes tickets nobody finished.
func (s *Server) sweepSecondFactors(ctx context.Context) {
	if s.secondFactor == nil {
		return
	}
	if _, err := s.secondFactor.SweepExpired(ctx); err != nil {
		s.log.Warn("sweeping expired second-factor tickets", "error", err)
	}
}

// sweepPasskeys removes ceremonies nobody answered.
func (s *Server) sweepPasskeys(ctx context.Context) {
	if !s.passkeys.Enabled() {
		return
	}
	if _, err := s.passkeys.SweepExpired(ctx); err != nil {
		s.log.Warn("sweeping expired passkey ceremonies", "error", err)
	}
}

func randomHandle() (string, error) {
	buffer := make([]byte, 32)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("read random bytes: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buffer), nil
}

func hashHandle(handle string) []byte {
	sum := sha256.Sum256([]byte(handle))
	return sum[:]
}

/*
ceremonySweepInterval is how often abandoned sign-ins are cleared.

Longer than either lifetime, because nothing depends on the sweep being prompt:
an expired row is already refused by the query that would have read it, so this
reclaims space rather than enforcing anything.
*/
const ceremonySweepInterval = 5 * time.Minute

// sweepCeremoniesPeriodically clears abandoned sign-ins until the context ends.
func (s *Server) sweepCeremoniesPeriodically(ctx context.Context) {
	ticker := time.NewTicker(ceremonySweepInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.sweepOAuth(ctx)
			s.sweepPasskeys(ctx)
			s.sweepSecondFactors(ctx)
			s.sweepRecovery(ctx)
			s.sweepConfirmations(ctx)
		}
	}
}

/*
isUniqueViolation reports a row the database refused as a duplicate.

Read from the error code rather than its text, which is localised and changes
between releases.
*/
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == pgerrcode.UniqueViolation
}
