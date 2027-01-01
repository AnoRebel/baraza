/*
Package push delivers notifications to a browser that is not open.

Web push, which is the open mechanism browsers already implement: an operator
generates a key pair once and needs no account with anybody. The push service
in the middle is whichever one the browser chose — Mozilla's, Google's,
Apple's — and none of them can read what is sent, because the payload is
encrypted to keys that never leave the device.

That last point is what makes this acceptable on a server whose premise is
self-hosting. The message passes through infrastructure the operator does not
control, and passes through it as ciphertext.
*/
package push

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"
	"uuid"

	webpush "github.com/SherClockHolmes/webpush-go"

	"github.com/AnoRebel/baraza/server/internal/db"
	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
)

/*
failureLimit is how many consecutive failures retire a subscription.

Some push services fail for a while and recover, so one failure means nothing.
A long run of them means nothing is listening, and continuing to try costs a
request per notification forever.
*/
const failureLimit = 10

// deliveryTimeout bounds one attempt, so a push service that stops answering
// does not hold a notification worker open.
const deliveryTimeout = 10 * time.Second

// ErrNotConfigured is returned when push is asked for on a server with no keys.
var ErrNotConfigured = errors.New("this server has not configured push notifications")

// Keys are the operator's VAPID pair, which identifies this server to a push
// service.
type Keys struct {
	Public  string
	Private string
	// Subject is a mailto: or https: address a push service can use to reach
	// the operator about a problem. Required by the specification.
	Subject string
}

/*
GenerateKeys makes a VAPID pair for an operator who has none.

Offered so that enabling push needs nothing but this server: a feature
requiring somebody to visit a website and paste a key back is one that does not
work on a server with no outbound access.
*/
func GenerateKeys() (Keys, error) {
	private, public, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		return Keys{}, fmt.Errorf("push: generating keys: %w", err)
	}
	return Keys{Public: public, Private: private}, nil
}

/*
Payload is what a device is told.

Deliberately small. It travels through a service the operator does not run, and
everything in it is visible to whoever holds the device — on a lock screen, to
anybody who can see the screen.
*/
type Payload struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	// Room is where activating the notification should go.
	Room string `json:"room,omitempty"`
	// Event names the message, so opening it can land on the right one.
	Event string `json:"event,omitempty"`
	// Thread is the root of the thread the message is in, if it is in one, so
	// that opening it opens the thread.
	Thread string `json:"thread,omitempty"`
	// Reply is whether answering the message, or marking it as read, may be
	// offered: only where its words are shown. Whether this person may post
	// there is for the answer to find out, since asking here would be more
	// queries for everybody a message reaches.
	Reply bool `json:"reply,omitempty"`
	// HostedElsewhere, beside Reply, is that another server hosts the
	// conversation. An answer there has no token, so one sent twice is posted
	// twice.
	HostedElsewhere bool `json:"hostedElsewhere,omitempty"`
	// Call marks a ring, which a device already showing the application
	// rings for itself, and which ends when the call stops ringing.
	Call string `json:"call,omitempty"`
	// Person is the account it is for, which Send fills in. Somebody else may
	// be signed in to that browser by now, and an answer must not go as them.
	Person string `json:"person,omitempty"`
}

// Service sends push notifications.
type Service struct {
	queries *dbgen.Queries
	log     *slog.Logger
	keys    Keys

	/*
		How a payload reaches a person, so that what is sent can be observed
		without a push service.

		The decision about how much of a message to disclose is made here, and
		a test of that decision has to see the payload. Reaching Mozilla to
		find out would make the rule untestable on a machine with no outbound
		access, which is the machine this is meant to run on.
	*/
	send func(ctx context.Context, userID uuid.UUID, payload Payload) error
	// observed is that send was replaced, and reaches everybody.
	observed bool
}

func NewService(pool *db.Pool, keys Keys, log *slog.Logger) *Service {
	service := &Service{queries: dbgen.New(pool), log: log, keys: keys}
	service.send = service.sendToDevices
	return service
}

// WithSending replaces delivery, for a caller that wants to observe payloads
// rather than send them.
func (s *Service) WithSending(
	send func(ctx context.Context, userID uuid.UUID, payload Payload) error,
) *Service {
	s.send, s.observed = send, true
	return s
}

/*
Enabled reports whether an operator has configured push.

Off until they generate keys, and off is a working state: notifications are
stored and shown in the application regardless. Push is how somebody hears
about one while the application is closed, not how it exists.
*/
func (s *Service) Enabled() bool {
	return s != nil && s.keys.Public != "" && s.keys.Private != ""
}

// PublicKey is what a browser needs in order to subscribe.
func (s *Service) PublicKey() string {
	if s == nil {
		return ""
	}
	return s.keys.Public
}

/*
Subscribe records where a device can be reached, and the session or the API
token it is made with, which is when it ends. The identifier is given here.
*/
func (s *Service) Subscribe(
	ctx context.Context,
	device dbgen.SavePushSubscriptionParams,
) (dbgen.PushSubscription, error) {
	device.ID = uuid.New()
	row, err := s.queries.SavePushSubscription(ctx, device)
	if err != nil {
		return dbgen.PushSubscription{}, fmt.Errorf("push: saving a subscription: %w", err)
	}
	return row, nil
}

// Subscribed reports whether a device is registered for this person.
func (s *Service) Subscribed(ctx context.Context, userID uuid.UUID, endpoint string) (bool, error) {
	found, err := s.queries.HasPushSubscription(ctx, dbgen.HasPushSubscriptionParams{Endpoint: endpoint, UserID: userID})
	if err != nil {
		return false, fmt.Errorf("push: looking for a subscription: %w", err)
	}
	return found, nil
}

// EndOver removes a person's devices whose session or token is over.
func (s *Service) EndOver(ctx context.Context, userID uuid.UUID) error {
	if err := s.queries.DeleteEndedPushSubscriptions(ctx, userID); err != nil {
		return fmt.Errorf("push: removing ended subscriptions: %w", err)
	}
	return nil
}

// Subscriptions lists a person's devices, so they can see and revoke them:
// those whose session or token is not over.
func (s *Service) Subscriptions(
	ctx context.Context,
	userID uuid.UUID,
) ([]dbgen.PushSubscription, error) {
	rows, err := s.queries.ListPushSubscriptions(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("push: listing subscriptions: %w", err)
	}
	return rows, nil
}

// Unsubscribe removes one device, scoped to its owner.
func (s *Service) Unsubscribe(ctx context.Context, id, userID uuid.UUID) error {
	if _, err := s.queries.DeletePushSubscription(ctx, dbgen.DeletePushSubscriptionParams{
		ID:     id,
		UserID: userID,
	}); err != nil {
		return fmt.Errorf("push: removing a subscription: %w", err)
	}
	return nil
}

/*
Reaches reports whether somebody has a device to push to.

One small query, for a caller that would otherwise do more to find out what to
send. Devices that cannot be read are none, as they are to Send.
*/
func (s *Service) Reaches(ctx context.Context, userID uuid.UUID) bool {
	if s.observed {
		return true
	}
	subscriptions, err := s.Subscriptions(ctx, userID)
	if err != nil {
		s.log.Error("cannot read whether somebody has a device", "userId", userID, "error", err)
	}
	return len(subscriptions) > 0
}

/*
Send delivers a payload to every device a person has subscribed.

Failures are per device. One phone whose subscription has expired must not stop
the notification reaching a laptop that is still listening, so each is tried
and the outcome recorded against that subscription alone.
*/
func (s *Service) Send(ctx context.Context, userID uuid.UUID, payload Payload) error {
	if !s.Enabled() {
		return nil
	}
	payload.Person = userID.String()
	return s.send(ctx, userID, payload)
}

// sendToDevices is the real delivery, to every device a person has subscribed.
func (s *Service) sendToDevices(ctx context.Context, userID uuid.UUID, payload Payload) error {

	subscriptions, err := s.Subscriptions(ctx, userID)
	if err != nil {
		return err
	}
	if len(subscriptions) == 0 {
		return nil
	}

	encoded, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("push: encoding a payload: %w", err)
	}

	for _, subscription := range subscriptions {
		s.deliver(ctx, subscription, encoded)
	}
	return nil
}

/*
deliver sends to one device and records what happened.

A subscription the push service reports as gone is removed at once rather than
counted as a failure: the service has said definitively that nothing is there,
and retrying it ten more times would be ignoring an answer.
*/
func (s *Service) deliver(
	ctx context.Context,
	subscription dbgen.PushSubscription,
	payload []byte,
) {
	attempt, cancel := context.WithTimeout(ctx, deliveryTimeout)
	defer cancel()

	response, err := webpush.SendNotificationWithContext(attempt, payload, &webpush.Subscription{
		Endpoint: subscription.Endpoint,
		Keys: webpush.Keys{
			P256dh: subscription.P256dhKey,
			Auth:   subscription.AuthKey,
		},
	}, &webpush.Options{
		Subscriber:      s.keys.Subject,
		VAPIDPublicKey:  s.keys.Public,
		VAPIDPrivateKey: s.keys.Private,
		// A notification nobody has read in a day is not worth waking a phone
		// for, and the application shows it whenever they next open it.
		TTL: int(24 * time.Hour / time.Second),
	})

	if err != nil {
		// The endpoint is not logged whole: anybody holding one can send to
		// that device, so it is a credential of sorts.
		s.log.Warn("push delivery failed",
			"service", endpointHost(subscription.Endpoint), "error", err)
		s.recordFailure(ctx, subscription.Endpoint)
		return
	}
	defer response.Body.Close()

	if Gone(response.StatusCode) {
		/*
			The push service says this subscription no longer exists — the
			browser was uninstalled, the permission revoked, the endpoint
			expired. Removed rather than retried: it will never work again, and
			keeping it means a request per notification forever.
		*/
		if err := s.queries.DeletePushSubscriptionByEndpoint(ctx, subscription.Endpoint); err != nil {
			s.log.Error("cannot remove an expired subscription", "error", err)
		}
		return
	}

	if response.StatusCode >= 400 {
		s.recordFailure(ctx, subscription.Endpoint)
		return
	}

	if err := s.queries.RecordPushSuccess(ctx, subscription.Endpoint); err != nil {
		s.log.Error("cannot record a push success", "error", err)
	}
}

func (s *Service) recordFailure(ctx context.Context, endpoint string) {
	if err := s.queries.RecordPushFailure(ctx, endpoint); err != nil {
		s.log.Error("cannot record a push failure", "error", err)
	}
}

/*
Gone reports whether a status means the subscription will never work again.

404 is the endpoint not existing and 410 is it having been withdrawn. Both are
final answers, distinct from a service that is merely unwell — which is why a
500 is counted as a failure and retried rather than treated as a removal.
*/
func Gone(status int) bool {
	return status == http.StatusNotFound || status == http.StatusGone
}

/*
Prune removes subscriptions that have failed too many times in a row, and those
whose session or token has run out, which are no longer sent to.

The push service never told us the first were gone; they simply stopped working.
Without this they are retried on every notification for as long as the account
exists.
*/
func (s *Service) Prune(ctx context.Context) (int64, error) {
	removed, err := s.queries.PrunePushSubscriptions(ctx, failureLimit)
	if err != nil {
		return 0, fmt.Errorf("push: pruning subscriptions: %w", err)
	}
	if removed > 0 {
		s.log.Info("removed push subscriptions that stopped working or ended", "count", removed)
	}
	return removed, nil
}

/*
endpointHost is the push service's host, for logging.

The full endpoint is a credential of sorts — anybody holding it can send to
that device — so it is never written to a log whole.
*/
func endpointHost(endpoint string) string {
	for i := len("https://"); i < len(endpoint); i++ {
		if endpoint[i] == '/' {
			return endpoint[:i]
		}
	}
	return endpoint
}
