/*
Package invitations issues and redeems the links and codes that admit somebody
to a channel or a server.

An invitation is a bearer credential: whoever holds it can use it. That shapes
everything here. The secret is stored hashed, so reading the database does not
yield working invitations. Revocation is immediate, because somebody who has
already been sent a link cannot be un-sent it. And every refusal is the same
refusal, because a message that distinguished "expired" from "no such
invitation" would tell somebody guessing that they had guessed correctly.
*/
package invitations

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/AnoRebel/baraza/server/internal/applications"
	"github.com/AnoRebel/baraza/server/internal/authz"
	"github.com/AnoRebel/baraza/server/internal/db"
	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/identity"
)

/*
ErrNotUsable is every refusal.

One error for expired, exhausted, revoked, bound to somebody else, and never
existed. Distinguishing them would turn the redemption endpoint into an oracle:
"expired" tells somebody guessing codes that they found a real one, which is
most of the work of guessing it.

The person who was legitimately sent an invitation and finds it expired is told
to ask for a new one, which is the same advice in every case.
*/
var ErrNotUsable = errors.New("that invitation cannot be used")

// ErrAlreadyUsed is returned when the same person redeems twice.
//
// Distinct from ErrNotUsable because it is no disclosure to somebody who held a
// working invitation. It admits nobody again: whether they are still in is for
// the caller to say.
var ErrAlreadyUsed = errors.New("you have already used this invitation")

// Invitation is one issued invitation, without its secret.
type Invitation struct {
	ID     uuid.UUID
	RoomID *uuid.UUID
	// Token and Code are set only when an invitation is first issued. They are
	// not stored, so they can never be shown again — which is what makes the
	// hash-only storage meaningful rather than theatre.
	Token string
	Code  string

	CreatedBy string
	// CreatorID is the account that issued it, nil once that account is gone.
	CreatorID *uuid.UUID
	BoundTo   string
	MaxUses   *int32
	Uses      int32
	ExpiresAt *time.Time
	RevokedAt *time.Time
	CreatedAt time.Time
	// MakerStopped says it would work, were its maker still allowed to let
	// people in. Worked out when it is read, and never stored.
	MakerStopped bool
}

// Usable reports whether an invitation would be accepted right now.
//
// For display, not for the decision: the decision is made in one statement
// against the database so that two people cannot both take the last use.
func (i Invitation) Usable() bool {
	switch {
	case i.RevokedAt != nil, i.MakerStopped:
		return false
	case i.ExpiresAt != nil && !i.ExpiresAt.After(time.Now()):
		return false
	case i.MaxUses != nil && i.Uses >= *i.MaxUses:
		return false
	default:
		return true
	}
}

// Service issues and redeems invitations.
type Service struct {
	queries *dbgen.Queries
}

func NewService(pool *db.Pool) *Service {
	return &Service{queries: dbgen.New(pool)}
}

// Terms are the conditions an invitation is issued under.
type Terms struct {
	// RoomID is the channel this admits somebody to. Nil for the server.
	RoomID *uuid.UUID
	// BoundTo restricts it to one email address, so forwarding it does not
	// work.
	BoundTo string
	// MaxUses is how many times it may be accepted. Nil is unlimited.
	MaxUses *int32
	// ExpiresIn is how long it lasts. Zero never expires.
	ExpiresIn time.Duration
	// WithCode issues a short code alongside the link, for reading aloud.
	WithCode bool
}

/*
MaxLifetime bounds how long an invitation may last.

A year, which is far longer than any real invitation and short enough that a
link forgotten in a chat log eventually stops working. An operator wanting a
permanent join link gets one by not setting an expiry at all, which is a
deliberate choice rather than a number that drifted.
*/
const MaxLifetime = 365 * 24 * time.Hour

// Issue creates an invitation and returns its secrets, once.
func (s *Service) Issue(
	ctx context.Context,
	by uuid.UUID,
	byAddress string,
	terms Terms,
) (Invitation, error) {
	if terms.ExpiresIn > MaxLifetime {
		return Invitation{}, fmt.Errorf("an invitation may last at most a year")
	}

	token, err := newSecret(32)
	if err != nil {
		return Invitation{}, err
	}

	params := dbgen.CreateInvitationParams{
		ID:               uuid.New(),
		TokenHash:        hash(token),
		RoomID:           terms.RoomID,
		CreatedBy:        &by,
		CreatedByAddress: byAddress,
		BoundTo:          optional(strings.ToLower(strings.TrimSpace(terms.BoundTo))),
		MaxUses:          terms.MaxUses,
	}

	if terms.ExpiresIn > 0 {
		expires := time.Now().Add(terms.ExpiresIn)
		params.ExpiresAt = &expires
	}

	code := ""
	if terms.WithCode {
		code, err = newCode()
		if err != nil {
			return Invitation{}, err
		}
		params.CodeHash = hash(code)
	}

	row, err := s.queries.CreateInvitation(ctx, params)
	if err != nil {
		return Invitation{}, fmt.Errorf("invitations: issuing: %w", err)
	}

	issued := invitationOf(row)
	// Returned here and never stored. Somebody who loses the link issues
	// another rather than recovering this one, which is what "stored hashed"
	// has to mean to be worth anything.
	issued.Token = token
	issued.Code = code

	return issued, nil
}

// Beginner starts a transaction: the database, or a transaction already held,
// inside which the new one can be undone alone.
type Beginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Admit lets somebody into the channel an invitation is for, using the queries
// it is given so that it is undone if the invitation turns out not to be theirs.
type Admit func(ctx context.Context, queries *dbgen.Queries, roomID uuid.UUID) error

/*
Redeem accepts an invitation somebody has looked at, on their behalf.

Using it up and letting them in are one transaction, so nobody loses an
invitation without getting in, and nobody gets in without using one. The check
and the increment are one statement, so two people accepting the last use of an
invitation cannot both succeed.

Given a transaction rather than the database, all of it stands or falls with
that one, which is how an account and the invitation it needs are made one step.
*/
func (s *Service) Redeem(
	ctx context.Context,
	on Beginner,
	invitation Invitation,
	userID uuid.UUID,
	admit Admit,
) error {
	return pgx.BeginFunc(ctx, on, func(tx pgx.Tx) error {
		queries := s.queries.WithTx(tx)

		// Who, before how many: the same person pressing twice is one use.
		recorded, err := queries.RecordInvitationUser(ctx, dbgen.RecordInvitationUserParams{
			InvitationID: invitation.ID,
			UserID:       userID,
		})
		if err != nil {
			return fmt.Errorf("invitations: recording who used one: %w", err)
		}
		if recorded == 0 {
			return ErrAlreadyUsed
		}

		stopped, err := makerStopped(ctx, queries, invitation)
		if err != nil {
			return err
		}
		if stopped {
			return ErrNotUsable
		}

		claimed, err := queries.RecordInvitationUse(ctx, invitation.ID)
		if err != nil {
			return fmt.Errorf("invitations: claiming a use: %w", err)
		}
		if claimed == 0 {
			// Revoked, expired, or exhausted — the statement's own conditions
			// decided, and which one it was is not disclosed.
			return ErrNotUsable
		}

		if invitation.RoomID == nil {
			return nil
		}
		return admit(ctx, queries, *invitation.RoomID)
	})
}

/*
Look reads an invitation without accepting it, and reports whether this person
has already accepted it. One they have is still theirs to look at, whatever has
become of it since; for anybody else it has to be usable now.

Nobody in particular, for somebody registering, is uuid.Nil().
*/
func (s *Service) Look(
	ctx context.Context,
	secret string,
	byCode bool,
	userID uuid.UUID,
	email string,
) (invitation Invitation, used bool, err error) {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return Invitation{}, false, ErrNotUsable
	}

	var row dbgen.Invitation
	if byCode {
		row, err = s.queries.FindInvitationByCodeHash(ctx, hash(normaliseCode(secret)))
	} else {
		row, err = s.queries.FindInvitationByTokenHash(ctx, hash(secret))
	}
	if errors.Is(err, pgx.ErrNoRows) {
		// The same refusal as every other. An invitation that never existed
		// must be indistinguishable from one that expired, or this tells
		// somebody guessing when they have guessed right.
		return Invitation{}, false, ErrNotUsable
	}
	if err != nil {
		return Invitation{}, false, fmt.Errorf("invitations: reading: %w", err)
	}
	invitation = invitationOf(row)

	used, err = s.queries.HasUsedInvitation(ctx, dbgen.HasUsedInvitationParams{
		InvitationID: row.ID,
		UserID:       userID,
	})
	if err != nil {
		return Invitation{}, false, fmt.Errorf("invitations: reading who used one: %w", err)
	}
	if used {
		return invitation, true, nil
	}

	// Bound to somebody else, or past using.
	if invitation.BoundTo != "" && !strings.EqualFold(strings.TrimSpace(email), invitation.BoundTo) {
		return Invitation{}, false, ErrNotUsable
	}
	if invitation.Usable() {
		invitation.MakerStopped, err = makerStopped(ctx, s.queries, invitation)
		if err != nil {
			return Invitation{}, false, err
		}
	}
	if !invitation.Usable() {
		return Invitation{}, false, ErrNotUsable
	}
	return invitation, false, nil
}

/*
makerStopped reports whether whoever made an invitation may no longer let people
in: suspended, banned from its channel, put out of it by somebody else, or
without the right to invite there, or to the server for one of the server's.

An application is judged by what it was approved for, wherever its account is,
and may do nothing once it is removed. Having left the channel is none of these,
and an account that was closed has nothing to be judged by.
*/
func makerStopped(ctx context.Context, queries *dbgen.Queries, invitation Invitation) (bool, error) {
	if invitation.CreatorID == nil {
		return false, nil
	}
	maker, err := queries.GetUserByID(ctx, *invitation.CreatorID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("invitations: reading who made one: %w", err)
	}
	if identity.IsSuspended(maker) {
		return true, nil
	}

	var held authz.Permissions
	application, err := queries.GetApplicationByAccount(ctx, &maker.ID)
	isApplication := err == nil
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		held, err = authz.NewService(queries).PermissionsFor(ctx, maker.ID)
	case err == nil && application.State != "approved":
		return true, nil
	case err == nil:
		held, err = applications.PermissionsOf(ctx, queries, application)
	}
	if err != nil {
		return false, fmt.Errorf("invitations: what the maker of one may do: %w", err)
	}
	if invitation.RoomID == nil {
		return !held.AllowsServer(authz.PermUserInvite).Allowed, nil
	}
	if !held.AllowsChannel(authz.PermChannelInvite, *invitation.RoomID).Allowed {
		return true, nil
	}
	banned, err := queries.IsBannedFromChannel(ctx, dbgen.IsBannedFromChannelParams{
		RoomID: *invitation.RoomID, UserID: maker.ID,
	})
	if err != nil {
		return false, fmt.Errorf("invitations: whether the maker of one is banned: %w", err)
	}
	if banned || isApplication {
		return banned, nil
	}
	putOut, err := queries.WasPutOutOfRoom(ctx, dbgen.WasPutOutOfRoomParams{
		RoomID: *invitation.RoomID, UserID: maker.ID,
	})
	if err != nil {
		return false, fmt.Errorf("invitations: how the maker of one left: %w", err)
	}
	return putOut, nil
}

// Revoke stops an invitation working, immediately.
//
// Immediate is the point: somebody who has already been sent a link cannot be
// un-sent it, so the only way to withdraw it is for the server to stop
// honouring it.
func (s *Service) Revoke(ctx context.Context, id, by uuid.UUID) (Invitation, error) {
	row, err := s.queries.RevokeInvitation(ctx, dbgen.RevokeInvitationParams{
		ID:        id,
		RevokedBy: &by,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Invitation{}, ErrNotUsable
	}
	if err != nil {
		return Invitation{}, fmt.Errorf("invitations: revoking: %w", err)
	}

	return invitationOf(row), nil
}

// Get finds an invitation by its identifier, which is not its secret.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (Invitation, error) {
	row, err := s.queries.GetInvitation(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Invitation{}, ErrNotUsable
	}
	if err != nil {
		return Invitation{}, fmt.Errorf("invitations: reading: %w", err)
	}
	return invitationOf(row), nil
}

// ForRoom lists a channel's invitations: all that still work, and the newest of
// those that are over, up to the limit.
func (s *Service) ForRoom(ctx context.Context, roomID uuid.UUID, limit int32) ([]Invitation, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}

	rows, err := s.queries.ListInvitationsForRoom(ctx, dbgen.ListInvitationsForRoomParams{
		RoomID: &roomID,
		Limit:  limit,
	})
	if err != nil {
		return nil, fmt.Errorf("invitations: listing: %w", err)
	}

	return s.listed(ctx, rows)
}

// ForServer lists invitations to the server itself.
func (s *Service) ForServer(ctx context.Context, limit int32) ([]Invitation, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}

	rows, err := s.queries.ListServerInvitations(ctx, limit)
	if err != nil {
		return nil, fmt.Errorf("invitations: listing: %w", err)
	}

	return s.listed(ctx, rows)
}

/*
listed puts those that still work first, then the newest.

The database ordered them by what is written on each; whether its maker may
still let people in is asked here, once for each maker, since one list is for
one channel or for the server.
*/
func (s *Service) listed(ctx context.Context, rows []dbgen.Invitation) ([]Invitation, error) {
	out := make([]Invitation, 0, len(rows))
	stopped := make(map[uuid.UUID]bool)
	for _, row := range rows {
		invitation := invitationOf(row)
		if invitation.Usable() && invitation.CreatorID != nil {
			maker := *invitation.CreatorID
			if _, asked := stopped[maker]; !asked {
				var err error
				if stopped[maker], err = makerStopped(ctx, s.queries, invitation); err != nil {
					return nil, err
				}
			}
			invitation.MakerStopped = stopped[maker]
		}
		out = append(out, invitation)
	}
	slices.SortStableFunc(out, func(a, b Invitation) int {
		if a.Usable() != b.Usable() {
			if a.Usable() {
				return -1
			}
			return 1
		}
		return b.CreatedAt.Compare(a.CreatedAt)
	})
	return out, nil
}

func invitationOf(row dbgen.Invitation) Invitation {
	invitation := Invitation{
		ID:        row.ID,
		RoomID:    row.RoomID,
		CreatedBy: row.CreatedByAddress,
		CreatorID: row.CreatedBy,
		MaxUses:   row.MaxUses,
		Uses:      row.Uses,
		ExpiresAt: row.ExpiresAt,
		RevokedAt: row.RevokedAt,
		CreatedAt: row.CreatedAt,
	}
	if row.BoundTo != nil {
		invitation.BoundTo = *row.BoundTo
	}
	return invitation
}

/*
newSecret makes a link token.

256 bits from the system's own source. Long enough that guessing is not a
strategy, which is what lets the link path be rate limited far more loosely
than the code path.
*/
func newSecret(bytes int) (string, error) {
	raw := make([]byte, bytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("invitations: generating a token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

/*
newCode makes a short code somebody can read aloud.

Base32 without padding, which excludes the characters that are misread when
spoken or typed: no 0 against O, no 1 against I. Ten characters is about fifty
bits — short enough to dictate over a phone, and far too short to be left
unguarded, which is why codes are rate limited much more strictly than links.
*/
func newCode() (string, error) {
	raw := make([]byte, 7)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("invitations: generating a code: %w", err)
	}

	encoded := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw)
	return strings.ToUpper(encoded[:codeLength]), nil
}

// codeLength is how many characters a short code has.
const codeLength = 10

// IsCode tells a short code from a link's secret, for registration, where
// somebody gives whichever they were sent and is not asked which it is.
func IsCode(secret string) bool { return len(normaliseCode(secret)) == codeLength }

// normaliseCode makes a typed code match an issued one.
//
// People type codes with spaces and hyphens and in whatever case their keyboard
// produces, and none of that is meant to be part of the secret.
func normaliseCode(code string) string {
	replacer := strings.NewReplacer(" ", "", "-", "", "_", "")
	return strings.ToUpper(replacer.Replace(strings.TrimSpace(code)))
}

/*
hash reduces a secret to what is stored.

SHA-256 rather than a password hash. A password is chosen by a person and
therefore guessable, which is what the slow hashes defend against; these are
256 and 50 bits from the system's own source, where the defence is the entropy
itself. A slow hash here would only make redemption slow.
*/
func hash(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

func optional(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}
