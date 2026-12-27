package rooms_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/AnoRebel/baraza/server/internal/db"
	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/events"
	"github.com/AnoRebel/baraza/server/internal/rooms"
)

/*
An archived room is not published to peers.

A room nobody can post in is not one to invite a stranger's server into, and
listing it would mean a peer browsing sees rooms that cannot be joined.

Tested here rather than through the API because archiving has no HTTP route —
an earlier version of this went through a path that does not exist and
therefore proved nothing.
*/
func TestArchivedRoomsAreNotPublished(t *testing.T) {
	service, queries, _ := newTestService(t)
	ctx := context.Background()

	owner := makeUser(t, queries, "amina")
	live := makeRoom(t, service, owner.ID, "general")
	retired := makeRoom(t, service, owner.ID, "retired")

	if _, err := service.Archive(ctx, retired.ID, owner.ID); err != nil {
		t.Fatalf("Archive: %v", err)
	}

	published, err := service.Published(ctx, 100)
	if err != nil {
		t.Fatalf("Published: %v", err)
	}

	var slugs []string
	for _, room := range published {
		slugs = append(slugs, room.Slug)
	}

	if slices.Contains(slugs, "retired") {
		t.Errorf("an archived room is published to peers: %v", slugs)
	}
	if !slices.Contains(slugs, "general") {
		t.Errorf("the live room is missing from %v", slugs)
	}
	_ = live
}

/*
A peer that has never been delivered to is still listed.

This is the common case, not an edge: a peer is listed the moment it is added,
before anything has been sent. An earlier version aggregated the last delivery
time with a cast that made it non-nullable, so the scan failed for exactly
every peer somebody had just added — the list was empty precisely when it
mattered most.
*/
func TestAPeerWithNothingDeliveredIsStillListed(t *testing.T) {
	service, queries, _ := newTestService(t)
	ctx := context.Background()

	owner := makeUser(t, queries, "amina")
	room := makeRoom(t, service, owner.ID, "general")

	if err := service.AddPeer(ctx, room.ID, "http://b.localhost:8112"); err != nil {
		t.Fatalf("AddPeer: %v", err)
	}

	peers, err := service.KnownPeers(ctx)
	if err != nil {
		t.Fatalf("KnownPeers: %v", err)
	}
	if len(peers) != 1 {
		t.Fatalf("KnownPeers returned %d peers, want 1", len(peers))
	}

	peer := peers[0]
	if peer.Server != "b.localhost" {
		t.Errorf("Server = %q, want b.localhost", peer.Server)
	}
	// The address is kept alongside the host, because one is identity and the
	// other is where to actually send.
	if peer.Address != "http://b.localhost:8112" {
		t.Errorf("Address = %q, want the address it was added with", peer.Address)
	}
	if !peer.Reachable {
		t.Error("a peer nothing has been tried against is not unreachable")
	}
}

/*
A peer shared across several rooms is one peer, counted.

Peers are recorded per room, so a server sharing four rooms has four rows.
"Who are we connected to" asks about servers, not rows.
*/
func TestAPeerInSeveralRoomsIsListedOnce(t *testing.T) {
	service, queries, _ := newTestService(t)
	ctx := context.Background()

	owner := makeUser(t, queries, "amina")
	for _, slug := range []string{"general", "market", "harbour"} {
		room := makeRoom(t, service, owner.ID, slug)
		if err := service.AddPeer(ctx, room.ID, "http://b.localhost:8112"); err != nil {
			t.Fatalf("AddPeer: %v", err)
		}
	}

	peers, err := service.KnownPeers(ctx)
	if err != nil {
		t.Fatalf("KnownPeers: %v", err)
	}
	if len(peers) != 1 {
		t.Fatalf("one peer in three rooms was listed %d times", len(peers))
	}
	if peers[0].Rooms != 3 {
		t.Errorf("Rooms = %d, want 3", peers[0].Rooms)
	}
}

/*
A replica never numbers events in a room it does not own.

This is the bug that matters most in this phase, and it was invisible until
somebody opened a replicated room: joining writes a member.joined event, which
took sequence 1 — the position the home server was also about to use. Its own
event is then rejected by the unique index on (room, sequence), and replication
into that room is broken for good.

So a local join on a replica records the membership and writes no event, and
every other path that would allocate a position refuses outright.
*/
func TestAReplicaAssignsNoSequences(t *testing.T) {
	service, queries, _ := newTestService(t)
	ctx := context.Background()

	owner := makeUser(t, queries, "amina")
	replica, err := service.Adopt(ctx, "townsquare", "Town square", "a.example.org", "public")
	if err != nil {
		t.Fatalf("Adopt: %v", err)
	}

	// Joining is the ordinary thing a person does, and must cost no position.
	if err := service.Join(ctx, replica.ID, owner.ID); err != nil {
		t.Fatalf("Join: %v", err)
	}

	highest, err := service.HighestSequence(ctx, replica.ID)
	if err != nil {
		t.Fatalf("HighestSequence: %v", err)
	}
	if highest != 0 {
		t.Fatalf("a local join took sequence %d in a replicated room", highest)
	}

	// And posting locally is refused rather than silently taking one.
	if _, err := service.SendMessage(ctx, replica.ID, owner.ID, "local write", ""); !errors.Is(err, rooms.ErrNotHome) {
		t.Fatalf("posting into a replica = %v, want ErrNotHome", err)
	}
}

/*
The home server's events fit, because nothing local took their positions.

The other half: a test that only checked "no local sequence" would pass against
a replica that refused everything. What must work is the home server's own
event arriving at the position it assigned.
*/
func TestAHomeServersEventFitsIntoAReplicaAfterALocalJoin(t *testing.T) {
	service, queries, _ := newTestService(t)
	ctx := context.Background()

	owner := makeUser(t, queries, "amina")
	replica, err := service.Adopt(ctx, "townsquare", "Town square", "a.example.org", "public")
	if err != nil {
		t.Fatalf("Adopt: %v", err)
	}
	if err := service.Join(ctx, replica.ID, owner.ID); err != nil {
		t.Fatalf("Join: %v", err)
	}

	homeKey, err := events.NewKeyPair("home-key")
	if err != nil {
		t.Fatalf("NewKeyPair: %v", err)
	}
	homeRing := events.NewKeyring(homeKey)
	verifying, err := events.KeyringFromPublished(homeRing.Published())
	if err != nil {
		t.Fatalf("KeyringFromPublished: %v", err)
	}

	nonce, err := events.NewNonce()
	if err != nil {
		t.Fatalf("NewNonce: %v", err)
	}
	incoming := events.Event{
		Room:      "townsquare@a.example.org",
		Sender:    "someone@a.example.org",
		Origin:    "a.example.org",
		Type:      events.TypeMessageSent,
		Sequence:  1,
		CreatedAt: events.Now(),
		Nonce:     nonce,
		Content:   json.RawMessage(`{"body":"the home server's first event"}`),
	}
	if err := homeRing.Sign(&incoming); err != nil {
		t.Fatalf("Sign: %v", err)
	}

	stored, _, err := service.AcceptForeignEvents(ctx, replica, "a.example.org", verifying,
		keysOnlyFromDeliverer{}, []events.Event{incoming})
	if err != nil {
		t.Fatalf("the home server's sequence 1 was refused: %v", err)
	}
	if len(stored) != 1 || stored[0].ID != incoming.ID {
		t.Fatalf("stored %d events, want the one delivered", len(stored))
	}
}

// keysOnlyFromDeliverer stands in for discovery in tests where every event was
// written by the server that delivered it, so no lookup should happen.
type keysOnlyFromDeliverer struct{}

func (keysOnlyFromDeliverer) Keys(context.Context, string) (*events.Keyring, error) {
	return nil, errors.New("no author keys should be needed here")
}

// authorKeys answers with the keys of whichever server wrote an event.
type authorKeys map[string]*events.Keyring

func (k authorKeys) Keys(_ context.Context, server string) (*events.Keyring, error) {
	if keyring, known := k[server]; known {
		return keyring, nil
	}
	return nil, errors.New("no such server")
}

/*
relay is a copy held here of a room on another server, with somebody on that
server and somebody on a third in it.
*/
type relay struct {
	service  *rooms.Service
	pool     *db.Pool
	queries  *dbgen.Queries
	room     dbgen.Room
	keys     authorKeys
	sequence int64
}

const relayHome, relayElsewhere = "a.example.org", "b.example.org"

func newRelay(t *testing.T) *relay {
	t.Helper()
	service, queries, pool := newTestService(t)
	r := &relay{service: service, pool: pool, queries: queries, keys: authorKeys{}}
	r.room = r.adopt(t, "townsquare")
	for _, server := range []string{relayHome, relayElsewhere} {
		key, err := events.NewKeyPair(server)
		if err != nil {
			t.Fatal(err)
		}
		r.keys[server] = events.NewKeyring(key)
	}
	return r
}

func (r *relay) adopt(t *testing.T, slug string) dbgen.Room {
	t.Helper()
	room, err := r.service.Adopt(context.Background(), slug, slug, relayHome, "public")
	if err != nil {
		t.Fatal(err)
	}
	return room
}

// from is an event signed by one of the two servers, its content as written.
func (r *relay) from(t *testing.T, server, slug string, kind events.Type, content string) events.Event {
	t.Helper()
	r.sequence++
	nonce, _ := events.NewNonce()
	event := events.Event{
		Room: slug + "@" + relayHome, Sender: "someone@" + server, Origin: server, Type: kind,
		Sequence: r.sequence, CreatedAt: events.Now(), Nonce: nonce, Content: json.RawMessage(content),
	}
	if err := r.keys[server].Sign(&event); err != nil {
		t.Fatal(err)
	}
	return event
}

// deliver hands a batch over as the room's home does.
func (r *relay) deliver(t *testing.T, room dbgen.Room, batch ...events.Event) []dbgen.Event {
	t.Helper()
	stored, _, err := r.service.AcceptForeignEvents(context.Background(), room, relayHome, r.keys[relayHome], r.keys, batch)
	if err != nil {
		t.Fatal(err)
	}
	return stored
}

func (r *relay) held(t *testing.T, event events.Event) dbgen.Event {
	t.Helper()
	held, err := r.queries.GetEventByID(context.Background(), event.ID)
	if err != nil {
		t.Fatal(err)
	}
	return held
}

// emptied is whether an event's content is gone, and is marked so.
func (r *relay) emptied(t *testing.T, event events.Event) bool {
	t.Helper()
	held := r.held(t, event)
	if (string(held.Content) == "{}") != (held.RedactedAt != nil) {
		t.Errorf("%s holds %s, marked as emptied at %v", event.Type, held.Content, held.RedactedAt)
	}
	return held.RedactedAt != nil
}

/*
The home decides about its whole conversation, so what it signs reaches any
message there. What a member's server signed and the home passed on reaches
only that member's own.
*/
func TestWhatAMembersServerSignedReachesOnlyTheirOwnMessages(t *testing.T) {
	r := newRelay(t)
	homes := r.from(t, relayHome, "townsquare", events.TypeMessageSent, `{"body":"the home's"}`)
	members := r.from(t, relayElsewhere, "townsquare", events.TypeMessageSent, `{"body":"a member's"}`)
	edit := r.from(t, relayElsewhere, "townsquare", events.TypeMessageEdited, `{"replaces":"`+homes.ID+`","body":"never said"}`)
	r.deliver(t, r.room, homes, members, edit,
		r.from(t, relayElsewhere, "townsquare", events.TypeMessageDeleted, `{"redacts":"`+homes.ID+`"}`))
	if r.emptied(t, homes) || !r.emptied(t, edit) {
		t.Error("a member's server changed the home's message")
	}

	r.deliver(t, r.room,
		r.from(t, relayHome, "townsquare", events.TypeMessageDeleted, `{"redacts":"`+members.ID+`","byModerator":true}`),
		r.from(t, relayHome, "townsquare", events.TypeMessageDeleted, `{"redacts":"`+homes.ID+`"}`))
	if !r.emptied(t, members) || !r.emptied(t, homes) {
		t.Error("the home's deletions left what they name")
	}
	// What was signed can still be checked, though the words are gone.
	if err := r.keys[relayHome].Verify(rooms.Verifiable(r.held(t, homes))); err != nil {
		t.Errorf("the deleted message no longer verifies: %v", err)
	}
}

/*
The message an event names is read as everything that shows a conversation
reads it: by the exact key of the event's own type. An event that names one
any other way is followed by nobody.
*/
func TestTheMessageAnEventNamesIsReadByItsExactKey(t *testing.T) {
	r := newRelay(t)
	const homes, own = "HOMES", "OWN"
	for name, c := range map[string]struct {
		kind    events.Type
		content string
		follow  bool
	}{
		"an edit, the exact key first":          {events.TypeMessageEdited, `{"replaces":"HOMES","Replaces":"OWN","body":"x"}`, false},
		"an edit, the exact key last":           {events.TypeMessageEdited, `{"Replaces":"OWN","replaces":"HOMES","body":"x"}`, false},
		"its own, the exact key first":          {events.TypeMessageEdited, `{"replaces":"OWN","Replaces":"HOMES","body":"x"}`, true},
		"its own, the exact key last":           {events.TypeMessageEdited, `{"Replaces":"HOMES","replaces":"OWN","body":"x"}`, true},
		"only a key like it":                    {events.TypeMessageEdited, `{"Replaces":"OWN","body":"x"}`, false},
		"an update, the exact key first":        {events.TypeMessageUpdated, `{"updates":"HOMES","Updates":"OWN","body":"x"}`, false},
		"a deletion, the exact key first":       {events.TypeMessageDeleted, `{"redacts":"HOMES","Redacts":"OWN"}`, false},
		"a deletion, the exact key last":        {events.TypeMessageDeleted, `{"Redacts":"OWN","redacts":"HOMES"}`, false},
		"its own deletion, the exact key first": {events.TypeMessageDeleted, `{"redacts":"OWN","Redacts":"HOMES"}`, true},
		"its own deletion, the exact key last":  {events.TypeMessageDeleted, `{"Redacts":"HOMES","redacts":"OWN"}`, true},
		"an edit naming another as a deletion":  {events.TypeMessageEdited, `{"replaces":"OWN","redacts":"HOMES","body":"x"}`, false},
		"an update naming another as an edit":   {events.TypeMessageUpdated, `{"updates":"OWN","replaces":"HOMES","body":"x"}`, false},
		"only another type's key":               {events.TypeMessageEdited, `{"updates":"OWN","body":"x"}`, false},
		"not text":                              {events.TypeMessageDeleted, `{"redacts":["HOMES"]}`, false},
		"nothing":                               {events.TypeMessageDeleted, `{"redacts":""}`, false},
	} {
		t.Run(name, func(t *testing.T) {
			theirs := r.from(t, relayHome, "townsquare", events.TypeMessageSent, `{"body":"the home's"}`)
			mine := r.from(t, relayElsewhere, "townsquare", events.TypeMessageSent, `{"body":"a member's"}`)
			change := r.from(t, relayElsewhere, "townsquare", c.kind,
				strings.NewReplacer(homes, theirs.ID, own, mine.ID).Replace(c.content))
			r.deliver(t, r.room, theirs, mine, change)

			if r.emptied(t, change) == c.follow {
				t.Errorf("followed: %t, want %t", !c.follow, c.follow)
			}
			if r.emptied(t, theirs) {
				t.Error("the home's message is gone")
			}
			if r.emptied(t, mine) != (c.follow && c.kind == events.TypeMessageDeleted) {
				t.Error("the member's own message is not as its deletion left it")
			}
		})
	}
}

/*
An event that arrives before the message it names is judged when the message
does, by the same rule.
*/
func TestAnEventIsJudgedWhenTheMessageItNamesArrives(t *testing.T) {
	r := newRelay(t)
	var log bytes.Buffer
	r.service = rooms.NewService(r.pool, nil, testServerName, slog.New(slog.NewTextHandler(&log, nil)))
	elsewhere := r.adopt(t, "harbour")
	homes := r.from(t, relayHome, "townsquare", events.TypeMessageSent, `{"body":"the home's"}`)
	members := r.from(t, relayElsewhere, "townsquare", events.TypeMessageSent, `{"body":"a member's"}`)

	edit := func(server, room, target string) events.Event {
		return r.from(t, server, room, events.TypeMessageEdited, `{"replaces":"`+target+`","body":"changed"}`)
	}
	notTheirs, theirOwn := edit(relayElsewhere, "townsquare", homes.ID), edit(relayElsewhere, "townsquare", members.ID)
	byTheHome := edit(relayHome, "townsquare", members.ID)
	deletion := r.from(t, relayElsewhere, "townsquare", events.TypeMessageDeleted, `{"redacts":"`+homes.ID+`"}`)
	anotherRooms := edit(relayHome, "harbour", homes.ID)
	r.deliver(t, elsewhere, anotherRooms)
	r.deliver(t, r.room, notTheirs, theirOwn, byTheHome, deletion)
	// Naming what has not arrived is ordinary; a real refusal stands out.
	if said := log.String(); strings.Contains(said, "level=WARN") || strings.Count(said, "level=INFO") != 5 {
		t.Errorf("before the messages, the log says %s", said)
	}
	log.Reset()

	r.deliver(t, r.room, homes, members)
	for _, refused := range []events.Event{notTheirs, deletion, anotherRooms} {
		if said := log.String(); strings.Count(said, "level=WARN") != 3 || !strings.Contains(said, "event="+refused.ID+" named="+homes.ID) {
			t.Errorf("the log does not say %s was refused: %s", refused.ID, said)
		}
	}
	for name, c := range map[string]struct {
		event events.Event
		gone  bool
	}{
		"an edit of somebody else's message": {notTheirs, true},
		"their own edit":                     {theirOwn, false},
		"the home's edit":                    {byTheHome, false},
		"a deletion of somebody else's":      {deletion, true},
		"an edit in another room":            {anotherRooms, true},
		"the home's message":                 {homes, false},
		"the member's message":               {members, false},
	} {
		if r.emptied(t, c.event) != c.gone {
			t.Errorf("%s: emptied %t, want %t", name, !c.gone, c.gone)
		}
	}
}

/*
What a message was changed to goes with it, in whatever order the changes, the
deletion and the message arrive; and what is handed on to be shown says so.
*/
func TestADeletionFromTheHomeEmptiesTheChanges(t *testing.T) {
	r := newRelay(t)
	for name, order := range map[string][][]int{
		"one at a time":       {{0}, {1}, {2}, {3}},
		"together":            {{0, 1, 2, 3}},
		"changes after it":    {{0, 3}, {1, 2}},
		"the message last":    {{1, 2, 3}, {0}},
		"together, backwards": {{3, 2, 1, 0}},
	} {
		t.Run(name, func(t *testing.T) {
			message := r.from(t, relayElsewhere, "townsquare", events.TypeMessageSent, `{"body":"first"}`)
			all := []events.Event{
				message,
				r.from(t, relayElsewhere, "townsquare", events.TypeMessageEdited, `{"replaces":"`+message.ID+`","body":"second"}`),
				r.from(t, relayElsewhere, "townsquare", events.TypeMessageUpdated, `{"updates":"`+message.ID+`","body":"third","version":1}`),
				r.from(t, relayHome, "townsquare", events.TypeMessageDeleted, `{"redacts":"`+message.ID+`"}`),
			}
			var last []dbgen.Event
			for _, batch := range order {
				var delivery []events.Event
				for _, which := range batch {
					delivery = append(delivery, all[which])
				}
				last = r.deliver(t, r.room, delivery...)
			}
			for _, event := range all[:3] {
				if !r.emptied(t, event) {
					t.Errorf("%s still says %s", event.Type, r.held(t, event).Content)
				}
			}
			for _, shown := range last {
				if shown.Type != string(events.TypeMessageDeleted) && (string(shown.Content) != "{}" || shown.RedactedAt == nil) {
					t.Errorf("%s is handed on to be shown as %s", shown.Type, shown.Content)
				}
			}
		})
	}
}
