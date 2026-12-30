package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"

	"github.com/AnoRebel/baraza/server/internal/audit"
	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/identity"
	"github.com/AnoRebel/baraza/server/internal/invitations"
	"github.com/AnoRebel/baraza/server/internal/settings"
)

/*
Registration policy: who may create an account here.

An operator's decision, changeable while the server runs. Closing registration
during a flood of spam accounts should not require a deployment — that is the
difference between a setting and a redeployment, and the person dealing with it
at two in the morning is the reason this is not a configuration file entry.
*/

var (
	// errRegistrationClosed is returned when nobody may register.
	errRegistrationClosed = errors.New("this server is not accepting new accounts")
	// errInvitationRequired is returned when only invited people may, to
	// somebody who brought no invitation.
	errInvitationRequired = errors.New("an invitation is required to create an account here")
	// errInvitationUnusable is returned there to somebody whose invitation is
	// no good.
	errInvitationUnusable = errors.New("that invitation cannot be used")
	// errDomainNotAllowed is returned when an address is outside the permitted
	// domains.
	errDomainNotAllowed = errors.New("accounts here are limited to particular email domains")
)

/*
mayRegister reports why registration is refused, or nil, and whether it takes an
invitation. That answer is for invitationFor and createAccount: the policy is
read once for each account, so one changed meanwhile cannot half apply.

Existing accounts are never affected: this governs creating one, and somebody
who registered under an open policy keeps their account when it closes. That is
what makes a policy change safe to try.
*/
func (s *Server) mayRegister(ctx context.Context, email string) (needsInvitation bool, err error) {
	switch s.registrationPolicy(ctx) {
	case "closed":
		return false, errRegistrationClosed

	case "domain":
		return false, s.emailDomainAllowed(ctx, email)

	case "invitation":
		return true, nil

	default:
		// "open", and anything unrecognised. A policy nobody can parse falls
		// back to the documented default rather than locking a server out of
		// its own registration.
		return false, nil
	}
}

// registrationPolicy is who may create an account here. Open with no settings
// service: a server that refused everybody because a service was not wired
// would be a worse failure than one that accepted them.
func (s *Server) registrationPolicy(ctx context.Context) string {
	if s.settings == nil {
		return "open"
	}
	return s.settings.Get(ctx, settings.RegistrationPolicy)
}

/*
invitationFor reads the invitation somebody is registering with, nil for none.
required is whether an account needs one, as mayRegister said.

An invitation that cannot be used is a refusal only where an account needs one.
Elsewhere it leads nowhere, which the person is told when they open it.

Every invitation that is no good is refused alike, for the same reason the
redemption endpoint gives one answer: distinguishing "expired" from "no such
invitation" during registration would make the registration form an oracle for
guessing codes.
*/
func (s *Server) invitationFor(
	c *echo.Context, secret, email string, required bool,
) (*seenInvitation, error) {
	ctx := c.Request().Context()
	if strings.TrimSpace(secret) == "" {
		if required {
			return nil, errInvitationRequired
		}
		return nil, nil
	}

	err := invitations.ErrNotUsable
	if s.invitationsOffered(ctx) {
		var seen seenInvitation
		seen, err = s.tryInvitation(c, secret, invitations.IsCode(secret), uuid.Nil(), email)
		if err == nil {
			return &seen, nil
		}
	}
	switch {
	case isRateLimited(err) && !required:
		// They go back to the invitation, which says the same if it is still so.
		c.Response().Header().Del("Retry-After")
		return nil, nil
	case !errors.Is(err, invitations.ErrNotUsable):
		return nil, err
	case required:
		return nil, errInvitationUnusable
	default:
		return nil, nil
	}
}

// invitationsOffered reports whether invitations work here at all: turning
// them off stops the ones already issued, on every way of using them.
func (s *Server) invitationsOffered(ctx context.Context) bool {
	return s.invitations != nil && s.settings != nil &&
		s.settings.Enabled(ctx, settings.FeatureInvitations)
}

/*
createAccount makes an account, and accepts the invitation it is made with.

One transaction, so that where an account needs an invitation, whoever comes
second to its last use is refused with nothing left behind. Elsewhere the
account stands without it.

Everything that needs no transaction comes first, and within it only its own
queries are used: asking the database for a second connection while holding one
is how many people signing up at once would leave each other waiting for ever.

required is whether an account needs the invitation, as mayRegister said. attach
is anything else the account cannot do without, or nil. uninvited is asked before
an account stands without the invitation it was to be made with, and may refuse;
nil never does.
*/
func (s *Server) createAccount(
	c *echo.Context,
	input identity.NewUser,
	invited *seenInvitation,
	required bool,
	attach func(ctx context.Context, queries *dbgen.Queries, user dbgen.User) error,
	uninvited func() error,
) (dbgen.User, error) {
	ctx := c.Request().Context()
	prepared, err := s.identity.PrepareUser(ctx, input)
	if err != nil {
		return dbgen.User{}, registrationError(err)
	}

	var (
		user     dbgen.User
		joined   *dbgen.Event
		accepted bool
	)
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		queries := s.queries.WithTx(tx)
		var err error
		if user, err = s.identity.CreateUserIn(ctx, queries, prepared); err != nil {
			return registrationError(err)
		}
		if attach != nil {
			if err := attach(ctx, queries, user); err != nil {
				return err
			}
		}
		if invited == nil {
			return nil
		}

		joined, err = s.redeemOn(ctx, tx, invited.invitation, user.ID)
		unusable := errors.Is(err, invitations.ErrNotUsable)
		switch {
		case err == nil:
			accepted = true
			return nil
		case required && unusable:
			return errInvitationUnusable
		case required:
			return err
		case !unusable:
			s.log.Error("cannot accept the invitation an account was made with",
				"userId", user.ID, "error", err)
		}
		if uninvited != nil {
			return uninvited()
		}
		return nil
	})
	if err != nil {
		return dbgen.User{}, err
	}

	s.identity.Created(ctx, user)
	// What every account holds, so somebody who has just joined can make a
	// channel rather than waiting for an administrator to notice them.
	s.grantMembership(ctx, user.ID)
	if joined != nil {
		s.rooms.Told(ctx, *joined)
	}
	if accepted {
		s.recordInvitation(c, user, invited.invitation, audit.ActionInvitationAccepted)
	}
	return user, nil
}

/*
emailDomainAllowed checks an address against the permitted domains.

Compared case-insensitively on the domain only. Subdomains are not matched:
"example.com" permits somebody@example.com and not somebody@mail.example.com,
because an operator listing a domain is naming the one they control and a
subdomain may be somebody else entirely.
*/
func (s *Server) emailDomainAllowed(ctx context.Context, email string) error {
	permitted := s.settings.Get(ctx, settings.RegistrationDomains)
	if strings.TrimSpace(permitted) == "" {
		// The domain policy with no domains permits nobody. Reported as the
		// domain refusal rather than as closed, because that is what it is:
		// an operator who has chosen this and not finished configuring it.
		return errDomainNotAllowed
	}

	at := strings.LastIndex(email, "@")
	if at < 0 {
		return errDomainNotAllowed
	}
	domain := strings.ToLower(strings.TrimSpace(email[at+1:]))

	for _, allowed := range strings.Split(permitted, ",") {
		if domain != "" && domain == strings.ToLower(strings.TrimSpace(allowed)) {
			return nil
		}
	}

	return errDomainNotAllowed
}

// invitationNeededResponse refuses an account for want of a good invitation.
type invitationNeededResponse struct {
	Message string `json:"message"`
	// Code says which: invitation_required for somebody who brought none, or
	// invitation_unusable for one that cannot be used.
	Code string `json:"code"`
}

/*
policyRefusal maps a policy refusal to a response.

Every one is 403 with its own message. A person refused registration needs to
know whether to ask for an invitation, use a different address, or give up —
and none of those is a client error to be corrected by retrying.
*/
func policyRefusal(c *echo.Context, err error) error {
	switch {
	case errors.Is(err, errRegistrationClosed):
		return echo.NewHTTPError(http.StatusForbidden,
			"this server is not accepting new accounts")
	case errors.Is(err, errInvitationRequired):
		return c.JSON(http.StatusForbidden,
			invitationNeededResponse{Message: err.Error(), Code: "invitation_required"})
	case errors.Is(err, errInvitationUnusable):
		return c.JSON(http.StatusForbidden,
			invitationNeededResponse{Message: err.Error(), Code: "invitation_unusable"})
	case errors.Is(err, errDomainNotAllowed):
		return echo.NewHTTPError(http.StatusForbidden,
			"accounts here are limited to particular email domains")
	default:
		return err
	}
}
