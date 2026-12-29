package identity

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
)

// nobodyStored is a store with no accounts in it.
type nobodyStored struct{ Store }

func (nobodyStored) GetUserByUsername(context.Context, string) (dbgen.User, error) {
	return dbgen.User{}, pgx.ErrNoRows
}

func (nobodyStored) GetUserByEmail(context.Context, *string) (dbgen.User, error) {
	return dbgen.User{}, pgx.ErrNoRows
}

// Only so many passwords are worked on together, each of them needing memory of
// its own: the next waits for one to finish, or until nobody waits for it.
func TestAPasswordWaitsItsTurn(t *testing.T) {
	nobody := NewService(nobodyStored{}, nil)
	unknown := Credentials{Username: "nobody", Password: "anything"}
	for name, work := range map[string]func(ctx context.Context) error{
		"checking": func(ctx context.Context) error {
			_, err := VerifyPassword(ctx, "anything", dummyPasswordHash)
			return err
		},
		"making": func(ctx context.Context) error {
			_, err := HashPassword(ctx, "a long enough passphrase")
			return err
		},
		"making a passcode": func(ctx context.Context) error {
			_, err := HashPasscode(ctx, "1234")
			return err
		},
		"signing in to no account": func(ctx context.Context) error {
			_, err := nobody.VerifyPasswordOnly(ctx, unknown)
			return err
		},
		"a session for no account": func(ctx context.Context) error {
			_, err := nobody.Authenticate(ctx, unknown, DeviceContext{}, time.Hour)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			for range cap(working) {
				working <- struct{}{}
			}
			given, giveUp := context.WithCancel(t.Context())
			waits, leaves := make(chan error, 1), make(chan error, 1)
			go func() { waits <- work(t.Context()) }()
			go func() { leaves <- work(given) }()
			select {
			case <-waits:
				t.Error("one more was done while all the places were taken")
			case <-time.After(100 * time.Millisecond):
			}
			giveUp()
			select {
			case err := <-leaves:
				if !errors.Is(err, context.Canceled) || errors.Is(err, ErrAuthenticationFailed) {
					t.Errorf("one given up ended in %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Error("one given up went on waiting")
			}
			for range cap(working) {
				<-working
			}
			select {
			case err := <-waits:
				if err != nil && !errors.Is(err, ErrAuthenticationFailed) {
					t.Errorf("the one that waited ended in %v", err)
				}
			case <-time.After(10 * time.Second):
				t.Error("the one that waited was never done")
			}
		})
	}
}
