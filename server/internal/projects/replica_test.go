package projects_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"uuid"

	"github.com/AnoRebel/baraza/server/internal/authz"
	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/dbtest"
	"github.com/AnoRebel/baraza/server/internal/projects"
	"github.com/AnoRebel/baraza/server/internal/rooms"
)

const replicaServerName = "replica.test"

/*
copyStream stores a home server's project events on a replica, as delivery
would: the same identifiers, the same order, nothing re-signed. The project's
room is adopted first, under the home's identifier, the first time.
*/
func copyStream(t *testing.T, r replica, project dbgen.Project, stream []dbgen.Event) dbgen.Room {
	t.Helper()
	ctx := context.Background()
	if err := r.queries.AdoptReplicaRoom(ctx, dbgen.AdoptReplicaRoomParams{
		ID: project.ID, Name: project.Name, Kind: "project", Visibility: "private", HomeServer: testServerName,
	}); err != nil {
		t.Fatal(err)
	}
	for _, event := range stream {
		if _, err := r.queries.StoreForeignEvent(ctx, dbgen.StoreForeignEventParams{
			ID: event.ID, RoomID: project.ID, Sequence: event.Sequence, SenderAddress: event.SenderAddress,
			RoomAddress: event.RoomAddress, OriginServer: event.OriginServer, Type: event.Type,
			Content: event.Content, ContentHash: event.ContentHash, CreatedAt: event.CreatedAt,
			Nonce: event.Nonce, Signature: event.Signature, KeyID: event.KeyID,
		}); err != nil {
			t.Fatal(err)
		}
	}
	room, err := r.queries.GetRoomByID(ctx, project.ID)
	if err != nil {
		t.Fatal(err)
	}
	return room
}

// withoutAttribution is rows with who did what removed — the columns a
// replica fills only for its own people — and the key, which names the home.
func withoutAttribution(rows projects.Rows) projects.Rows {
	rows.Project.Key, rows.Project.CreatedBy = "", ""
	for address, member := range rows.Members {
		member.AddedBy = ""
		rows.Members[address] = member
	}
	for id, row := range rows.Labels {
		rows.Labels[id] = row
	}
	for id, cycle := range rows.Cycles {
		cycle.CreatedBy = ""
		rows.Cycles[id] = cycle
	}
	for id, milestone := range rows.Milestones {
		milestone.CreatedBy = ""
		rows.Milestones[id] = milestone
	}
	for id, issue := range rows.Issues {
		issue.DeletedBy = ""
		for assignee := range issue.Assignees {
			issue.Assignees[assignee] = ""
		}
		rows.Issues[id] = issue
	}
	for key, relation := range rows.Relations {
		relation.CreatedBy = ""
		rows.Relations[key] = relation
	}
	return rows
}

/*
A replica's tables are what its stream says, whether it followed the stream as
it grew or was built from it in one go. People of the replica's own server are
its members and assignees by account; everybody else by address. The project is
read on the replica under a key naming its home, by one of the replica's own
people, and a change to anything it holds — a state removed, a label taken off
— reaches the replica as it did the home.
*/
func TestAReplicaHoldsWhatItsStreamSays(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	amina := f.person(t, "amina")
	access := f.project(t, amina, "FED")
	must(f.projects.SetFederated(ctx, amina, access, true))
	access, err := f.projects.ProjectByID(ctx, amina, access.Project.ID)
	must(err)
	must(f.projects.SetMember(ctx, amina, access, "dalila@"+replicaServerName, "member"))
	must(f.projects.SetMember(ctx, amina, access, "esi@elsewhere.example", "admin"))
	label, err := f.projects.AddLabel(ctx, amina, access, "backend", "#2563eb")
	must(err)
	review, err := f.projects.AddState(ctx, amina, access, projects.NewState{Name: "Review"})
	must(err)
	first := f.issue(t, amina, access, "Replicate the stream")
	second := f.issue(t, amina, access, "Show it on the replica")
	_, _, err = f.projects.Assign(ctx, amina, access, first, "amina")
	must(err)
	_, err = f.projects.SetLabel(ctx, amina, access, first, label.ID, true)
	must(err)
	_, err = f.projects.Transition(ctx, amina, access, second, review.ID, nil)
	must(err)

	stream, err := f.projects.Stream(ctx, access.Project.ID)
	must(err)
	half := len(stream) / 2

	// One replica follows along, given the stream in two deliveries.
	live := newReplicaOn(t, "projectsreplica", replicaServerName)
	_, err = live.queries.CreateUser(ctx, dbgen.CreateUserParams{
		ID: uuid.New(), Username: "dalila", UsernameFolded: "dalila", DisplayName: "Dalila",
	})
	must(err)
	room := copyStream(t, live, access.Project, stream[:half])
	must(live.projects.Replicate(ctx, room))
	room = copyStream(t, live, access.Project, stream)
	must(live.projects.Replicate(ctx, room))
	if held, err := live.projects.CurrentRows(ctx, access.Project.ID); err != nil || len(held.States) != 4 {
		t.Fatalf("before the home changes anything, the replica holds %d states (%v), want 4", len(held.States), err)
	}

	// A view somebody here keeps of the replica is theirs, not the project's:
	// saved while the home is read-only to them, and kept through what follows.
	dalila, err := live.queries.GetUserByUsername(ctx, "dalila")
	must(err)
	reader := projects.Actor{ID: dalila.ID, Permissions: authz.Resolve(nil)}
	seen, err := live.projects.ProjectByKey(ctx, reader, "FED@"+testServerName)
	must(err)
	labelled := projects.BoardFilter{Label: "backend"}
	view, err := live.projects.SaveView(ctx, reader, &seen, projects.NewView{
		Name: "Backend", Layout: "board", Filter: projects.ViewFilter{Label: labelled.Label}, Shared: true,
	})
	if err != nil {
		t.Fatalf("a member could not keep a view of the replica: %v", err)
	}
	if board, err := live.projects.Board(ctx, seen, labelled, 0); err != nil || cardsOn(board) != 1 {
		t.Errorf("the view's board shows %d issues (%v), want the one labelled", cardsOn(board), err)
	}

	// Then the home changes things the replica already holds.
	inProgress := uuid.Nil()
	for _, state := range f.states(t, access) {
		if state.Name == "In progress" {
			inProgress = state.ID
		}
	}
	must(f.projects.RemoveState(ctx, amina, access, review.ID, &inProgress))
	_, err = f.projects.SetLabel(ctx, amina, access, first, label.ID, false)
	must(err)
	stream, err = f.projects.Stream(ctx, access.Project.ID)
	must(err)
	room = copyStream(t, live, access.Project, stream)
	must(live.projects.Replicate(ctx, room))

	// The other is built from the whole stream at once.
	rebuilt := newReplicaOn(t, "projectsreplicarebuilt", replicaServerName)
	_, err = rebuilt.queries.CreateUser(ctx, dbgen.CreateUserParams{
		ID: uuid.New(), Username: "dalila", UsernameFolded: "dalila", DisplayName: "Dalila",
	})
	must(err)
	must(rebuilt.projects.Replicate(ctx, copyStream(t, rebuilt, access.Project, stream)))

	// A replica's members elsewhere and its switch are its home's to act on:
	// the replica offers its home's project to nobody.
	must(live.projects.SyncReplicas(ctx))
	var offers int
	must(live.pool.QueryRow(ctx, "SELECT count(*) FROM project_replicas").Scan(&offers))
	if offers != 0 {
		t.Errorf("the replica means to offer its home's project to %d servers", offers)
	}

	followed, err := live.projects.CurrentRows(ctx, access.Project.ID)
	must(err)
	whole, err := rebuilt.projects.CurrentRows(ctx, access.Project.ID)
	must(err)
	sameRows(t, "the replica that followed along", followed, "the replica built at once", whole)

	home, err := f.projects.CurrentRows(ctx, access.Project.ID)
	must(err)
	sameRows(t, "the replica", withoutAttribution(followed), "the home", withoutAttribution(home))
	if _, held := followed.States[review.ID]; held {
		t.Error("the replica still holds a state its home removed")
	}

	seen, err = live.projects.ProjectByKey(ctx, reader, "FED@"+testServerName)
	if err != nil {
		t.Fatalf("a member on the replica cannot see the project under its home's key: %v", err)
	}
	if !projects.IsReplica(seen.Project) || projects.HomeOf(seen.Project) != testServerName || seen.Role != "member" {
		t.Errorf("the replica's project is %+v as %q", seen.Project, seen.Role)
	}
	for _, permission := range []authz.Permission{authz.PermIssueCreate, authz.PermIssueTransition} {
		if decision := seen.Allows(permission); decision.Allowed || !strings.Contains(decision.Reason, testServerName) {
			t.Errorf("on the replica, %s is answered %+v; changes are made on its home", permission, decision)
		}
	}
	board, err := live.projects.Board(ctx, seen, projects.BoardFilter{}, 0)
	must(err)
	if cards := cardsOn(board); cards != 2 {
		t.Errorf("the replica's board shows %d issues, want 2", cards)
	}
	if kept, _, err := live.projects.OpenView(ctx, reader, view.ID); err != nil || kept.Name != "Backend" {
		t.Errorf("the view kept of the replica is gone after it followed its home: %v", err)
	}
	if views, err := live.projects.Views(ctx, reader, &seen); err != nil || len(views) != 1 {
		t.Errorf("the replica lists %d views (%v), want the one kept", len(views), err)
	}
	if board, err := live.projects.Board(ctx, seen, labelled, 0); err != nil || cardsOn(board) != 0 {
		t.Errorf("the view's board shows %d issues (%v); its home took the label off", cardsOn(board), err)
	}
	if _, _, err := live.projects.IssueByIdentifier(ctx, reader, "FED@"+testServerName+"-1"); err != nil {
		t.Errorf("an issue cannot be found by its identifier on the replica: %v", err)
	}
	if _, _, err := live.projects.IssueByIdentifier(ctx, reader, "FED-1"); err == nil {
		t.Error("FED-1 names the replica's issue, as though the project were this server's")
	}
}

func cardsOn(board projects.Board) int {
	cards := 0
	for _, column := range board.Columns {
		cards += len(column.Cards)
	}
	return cards
}

/*
A replica meets an event it has no rule for and stops there, saying why on the
project, holding what it held. Discarding it removes it and its issues'
discussions — at its home's word, and nobody else's.
*/
func TestAReplicaStopsAtWhatItCannotApplyAndIsDiscardedByItsHome(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	amina := f.person(t, "amina")
	access := f.project(t, amina, "STP")
	f.issue(t, amina, access, "Something to hold")
	stream, err := f.projects.Stream(ctx, access.Project.ID)
	if err != nil {
		t.Fatal(err)
	}

	r := newReplicaOn(t, "projectsreplica", replicaServerName)
	room := copyStream(t, r, access.Project, stream)
	if err := r.projects.Replicate(ctx, room); err != nil {
		t.Fatal(err)
	}
	before, err := r.projects.CurrentRows(ctx, access.Project.ID)
	if err != nil {
		t.Fatal(err)
	}

	unknown := stream[len(stream)-1]
	unknown.ID, unknown.Sequence, unknown.Type = "$from-a-newer-server", unknown.Sequence+1, "project.something_new"
	copyStream(t, r, access.Project, []dbgen.Event{unknown})
	if err := r.projects.Replicate(ctx, room); err == nil {
		t.Fatal("a replica applied a stream holding an event it has no rule for")
	}
	project, err := r.queries.GetProjectByID(ctx, access.Project.ID)
	if err != nil {
		t.Fatal(err)
	}
	if project.ReplicaError == "" {
		t.Error("the replica stopped without saying why")
	}
	after, err := r.projects.CurrentRows(ctx, access.Project.ID)
	if err != nil {
		t.Fatal(err)
	}
	sameRows(t, "the stopped replica", after, "the replica before", before)

	// Once it can apply its stream — here, the event it could not is gone, as
	// though this server were updated — it resumes without waiting for more.
	if err := r.projects.ResumeIfStopped(ctx, room); err == nil {
		t.Error("a replica still unable to apply its stream resumed")
	}
	if _, err := r.pool.Exec(ctx, "DELETE FROM events WHERE id = $1", unknown.ID); err != nil {
		t.Fatal(err)
	}
	if err := r.projects.ResumeIfStopped(ctx, room); err != nil {
		t.Fatal(err)
	}
	if project, err = r.queries.GetProjectByID(ctx, access.Project.ID); err != nil || project.ReplicaError != "" {
		t.Errorf("the replica is still stopped: %q (%v)", project.ReplicaError, err)
	}

	if removed, err := r.projects.DiscardReplica(ctx, access.Project.ID, "somebody.else"); err != nil || removed {
		t.Fatalf("another server had the replica discarded: %v %v", removed, err)
	}
	if removed, err := r.projects.DiscardReplica(ctx, access.Project.ID, testServerName); err != nil || !removed {
		t.Fatalf("the home server could not have its replica discarded: %v %v", removed, err)
	}
	var left int
	if err := r.pool.QueryRow(ctx, "SELECT count(*) FROM rooms").Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Errorf("%d rooms remain after the replica was discarded", left)
	}
}

/*
A stream naming something of another project — an issue, a state, a
conversation held here — is not followed: the replica stops and says why, and
what it named is as it was, reached by nobody new.
*/
func TestAReplicaTakesNothingOfAnotherProjects(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	amina := f.person(t, "amina")
	access := f.project(t, amina, "TAK")
	issue := f.issue(t, amina, access, "Named by its own stream")
	stream, err := f.projects.Stream(ctx, access.Project.ID)
	if err != nil {
		t.Fatal(err)
	}

	r := newReplicaOn(t, "projectsreplica", replicaServerName)
	here := fixture{projects: r.projects, queries: r.queries, pool: r.pool}
	dalila := here.person(t, "dalila")
	own := here.project(t, dalila, "OWN")
	theirs := here.issue(t, dalila, own, "Not for elsewhere")
	before, err := r.projects.CurrentRows(ctx, own.Project.ID)
	if err != nil {
		t.Fatal(err)
	}

	room := copyStream(t, r, access.Project, stream)
	if err := r.queries.AddRoomPeer(ctx, dbgen.AddRoomPeerParams{
		RoomID: room.ID, Peer: testServerName, Address: "https://" + testServerName,
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.projects.Replicate(ctx, room); err != nil {
		t.Fatal(err)
	}

	last := stream[len(stream)-1]
	state := here.states(t, own)[0].ID.String()
	var log bytes.Buffer
	r.projects = projects.NewService(r.pool, rooms.NewService(r.queries, nil, replicaServerName, dbtest.Logger()),
		slog.New(slog.NewTextHandler(&log, nil)))
	for name, named := range map[string]struct {
		kind    string
		content map[string]any
	}{
		"an issue": {"issue.created", map[string]any{
			"issue": theirs.ID.String(), "key": "TAK-9", "title": "Taken", "state": f.states(t, access)[0].ID.String()}},
		"a state":                      {"project.state_added", map[string]any{"state": state, "name": "Taken", "position": 1}},
		"a state an issue is moved to": {"issue.state_changed", map[string]any{"issue": issue.ID.String(), "new": state}},
		"an issue it is related to": {"issue.related", map[string]any{
			"issue": issue.ID.String(), "kind": "blocks", "other": theirs.ID.String()}},
	} {
		t.Run(name, func(t *testing.T) {
			foreign := last
			foreign.ID, foreign.Sequence, foreign.Type = "$names-another-project", last.Sequence+1, named.kind
			foreign.Content, _ = json.Marshal(named.content)
			copyStream(t, r, access.Project, []dbgen.Event{foreign})
			if err := r.projects.Replicate(ctx, room); err == nil {
				t.Error("the replica followed it")
			}
			// Its people are told that it stopped and why, and the operator what
			// was named and whose it is.
			held := theirs.ID.String()
			if strings.Contains(name, "state") {
				held = state
			}
			project, err := r.queries.GetProjectByID(ctx, room.ID)
			if err != nil || project.ReplicaError != projects.ErrNamesAnothersOwn.Error() {
				t.Errorf("the project says %q (%v)", project.ReplicaError, err)
			}
			if said := log.String(); !strings.Contains(said, "id="+held) || !strings.Contains(said, "heldBy="+own.Project.ID.String()) {
				t.Errorf("the log says %s", said)
			}
			log.Reset()
			after, err := r.projects.CurrentRows(ctx, own.Project.ID)
			if err != nil {
				t.Fatal(err)
			}
			sameRows(t, "the project here", after, "it before", before)
			if peers, err := r.queries.RoomPeers(ctx, theirs.ID); err != nil || len(peers) != 0 {
				t.Errorf("its conversation now goes to %v (%v)", peers, err)
			}
			if _, err := r.pool.Exec(ctx, "DELETE FROM events WHERE id = $1", foreign.ID); err != nil {
				t.Fatal(err)
			}
			if err := r.projects.Replicate(ctx, room); err != nil {
				t.Errorf("without it, the replica does not resume: %v", err)
			}
		})
	}

	/*
		A stream that is not followed is still held, so what lists the issues
		made from a conversation here takes no issue on its word: not one of
		another project's, and not something that is no identifier at all.
	*/
	for i, named := range []string{theirs.ID.String(), "no identifier"} {
		claimed := last
		claimed.ID, claimed.Sequence, claimed.Type = "$claims-"+named, last.Sequence+int64(i)+1, "issue.created"
		claimed.Content, _ = json.Marshal(map[string]any{
			"issue": named, "originChannel": theirs.ID.String(), "originEvent": "$any"})
		copyStream(t, r, access.Project, []dbgen.Event{claimed})
		if made, err := r.queries.ListIssuesFromRoom(ctx, dbgen.ListIssuesFromRoomParams{
			UserID: dalila.ID, RoomID: theirs.ID.String(),
		}); err != nil || len(made) != 0 {
			t.Errorf("naming %q, the conversation lists %v (%v)", named, made, err)
		}
	}
}
