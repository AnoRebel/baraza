package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"uuid"

	"github.com/labstack/echo/v5"

	"github.com/AnoRebel/baraza/server/internal/audit"
	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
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
	// errInvitationRequired is returned when only invited people may.
	errInvitationRequired = errors.New("an invitation is required to create an account here")
	// errDomainNotAllowed is returned when an address is outside the permitted
	// domains.
	errDomainNotAllowed = errors.New("accounts here are limited to particular email domains")
)

/*
mayRegister reports why registration is refused, or nil.

Existing accounts are never affected: this governs creating one, and somebody
who registered under an open policy keeps their account when it closes. That is
what makes a policy change safe to try.
*/
func (s *Server) mayRegister(ctx context.Context, email, invitation string) error {
	switch s.registrationPolicy(ctx) {
	case "closed":
		return errRegistrationClosed

	case "invitation":
		return s.invitationAdmits(ctx, invitation, email)

	case "domain":
		return s.emailDomainAllowed(ctx, email)

	default:
		// "open", and anything unrecognised. A policy nobody can parse falls
		// back to the documented default rather than locking a server out of
		// its own registration.
		return nil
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
invitationAdmits checks the invitation somebody registered with.

Only whether it would be accepted, not accepting it: the account does not exist
yet, so there is nobody to record as having used it. That happens once it does,
in acceptWhileRegistering.

That leaves a window in which two people both pass this check with one use left.
The second still gets an account, which is the lesser of the two failures
available, but not into the channel.

Every refusal is the same refusal, for the same reason the redemption endpoint
gives one: distinguishing "expired" from "no such invitation" during
registration would make the registration form an oracle for guessing codes.
*/
func (s *Server) invitationAdmits(ctx context.Context, secret, email string) error {
	if !s.invitationsOffered(ctx) {
		return errInvitationRequired
	}

	_, err := s.lookAtInvitation(ctx, secret, invitations.IsCode(secret), uuid.Nil(), email)
	if errors.Is(err, invitations.ErrNotUsable) {
		return errInvitationRequired
	}
	return err
}

// invitationsOffered reports whether invitations work here at all: turning
// them off stops the ones already issued, on every way of using them.
func (s *Server) invitationsOffered(ctx context.Context) bool {
	return s.invitations != nil && s.settings != nil &&
		s.settings.Enabled(ctx, settings.FeatureInvitations)
}

/*
acceptWhileRegistering accepts, for a new account, the invitation it was made
with, and lets it into the channel that names.

Nothing here refuses: the account exists by now, and under an open policy it
needed no invitation. One that cannot be used leads nowhere, which the person
is told when they open it.
*/
func (s *Server) acceptWhileRegistering(c *echo.Context, user dbgen.User, secret, email string) {
	ctx := c.Request().Context()
	if strings.TrimSpace(secret) == "" || !s.invitationsOffered(ctx) {
		return
	}

	seen, err := s.acceptInvitation(ctx, secret, invitations.IsCode(secret), user.ID, email)
	switch {
	case errors.Is(err, invitations.ErrNotUsable):
	case err != nil:
		s.log.Error("cannot accept the invitation an account was made with",
			"userId", user.ID, "error", err)
	default:
		s.recordInvitation(c, user, seen.invitation, audit.ActionInvitationAccepted)
	}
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

/*
policyRefusal maps a policy refusal to a response.

Every one is 403 with its own message. A person refused registration needs to
know whether to ask for an invitation, use a different address, or give up —
and none of those is a client error to be corrected by retrying.
*/
func policyRefusal(err error) error {
	switch {
	case errors.Is(err, errRegistrationClosed):
		return echo.NewHTTPError(http.StatusForbidden,
			"this server is not accepting new accounts")
	case errors.Is(err, errInvitationRequired):
		return echo.NewHTTPError(http.StatusForbidden,
			"an invitation is required to create an account here")
	case errors.Is(err, errDomainNotAllowed):
		return echo.NewHTTPError(http.StatusForbidden,
			"accounts here are limited to particular email domains")
	default:
		return err
	}
}
