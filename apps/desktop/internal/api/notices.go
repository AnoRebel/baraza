package api

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
)

/*
Notices, by which a baraza says what somebody is to be told of.

It sends one for each message, in every conversation they are in, by all it knows
of what they chose. A message itself arrives only for a conversation that has been
opened since the application started, and then all of them do. So where notices
come, banners are raised from those and from nothing else, and there is one for a
message and never two.

They are asked for as the connection is made, and the answer says whether they
come. Older versions know neither, and there a banner is raised from the message.
*/
const (
	noticesQuery  = "?notices=1"
	noticesHeader = "Baraza-Notices"
)

/*
What came while there was no connection is told of as well, one notice for each
conversation, to a connection that says since when. That is by the clock of the
baraza, whose answer says in timeHeader what time it is there, in milliseconds:
this computer's may be wrong.
*/
const (
	sinceQuery = "&since="
	timeHeader = "Baraza-Time"
	// What was on its way as the connection was lost.
	missedMargin = time.Minute
)

/*
The most messages that are remembered for what was last heard of them. The oldest
go first, and before any that were told of those that were not. But not the newest
of those either, whose notice may still come: that one was deleted is all that
keeps it from being shown.
*/
const (
	heardMost   = 200
	heardNewest = 50
)

/*
memory is what is kept from one connection to the next, while they are to the
same baraza as the same person: what was said of each message, so that none is
told of twice, and when the connection was last known to be alive.
*/
type memory struct {
	server, who string
	heard       *heard
	// In milliseconds, by the baraza's clock, or 0 where that is not known.
	alive int64
}

/*
of is whether this was kept for somebody at a server. Who had the connection may
not have been known yet as it opened. It was them, or it would have been forgotten
since: see hangUp.
*/
func (m *memory) of(service *Service, server, who string) bool {
	return m != nil && m.server == server && who != "" && (m.who == "" || service.nowAt(server, m.who) == who)
}

/*
heard is what connections that have notices have said of each message.

What becomes of a message is told apart from the notice of it, and may come
first: a deletion of what has no banner yet has to keep it from having one.
*/
type heard struct {
	messages map[string]*latest
	order    []string
}

// latest is what was last heard of one message.
type latest struct {
	words string
	// The place in the conversation of what gave it these words.
	sequence int64
	// That is the end of it, whatever comes after.
	gone bool
	// Whether its notice has come, and it was shown or did not need to be.
	told bool
}

func (h *heard) of(message string) *latest {
	if known := h.messages[message]; known != nil {
		return known
	}
	if len(h.order) == heardMost {
		older := h.order[:heardMost-heardNewest]
		oldest := max(0, slices.IndexFunc(older, func(id string) bool { return !h.messages[id].told }))
		delete(h.messages, h.order[oldest])
		h.order = slices.Delete(h.order, oldest, oldest+1)
	}
	is := &latest{}
	h.messages[message] = is
	h.order = append(h.order, message)
	return is
}

// says takes words for the message, if they are later than those it has.
func (l *latest) says(words string, sequence int64) bool {
	if l.gone || sequence <= l.sequence {
		return false
	}
	l.words, l.sequence = words, sequence
	return true
}

/*
announceNotice raises a banner for a message that somebody is to be told of.

That they are is the server's to say, and that they did not write it themselves.
What only this side knows is still asked here: whether it is in front of them, and
whether its words may be shown.
*/
func (b *LiveBridge) announceNotice(server string, data []byte) {
	if b.heard == nil {
		// Not promised, so the message itself is what is shown. One can come all
		// the same from another part of the server that was updated first.
		return
	}
	var notice struct {
		RoomID  string `json:"roomId"`
		Payload struct {
			Message         string `json:"message"`
			Name            string `json:"name"`
			Direct          bool   `json:"direct"`
			HostedElsewhere bool   `json:"hostedElsewhere"`
			NoReply         bool   `json:"noReply"`
			Thread          string `json:"thread"`
			SenderName      string `json:"senderName"`
			// Body is text already, not Markdown.
			Body     string `json:"body"`
			Reason   string `json:"reason"`
			Sequence int64  `json:"sequence"`
			// Missed is how many this one stands for, being the newest of what
			// came to its conversation while there was no connection.
			Missed int `json:"missed"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(data, &notice); err != nil || notice.RoomID == "" || notice.Payload.Message == "" {
		return
	}
	said := notice.Payload
	message := b.heard.of(said.Message)
	later := message.says(said.Body, said.Sequence)
	if message.told && later {
		b.reworded(server, notice.RoomID, said.Message, message.words)
	}
	if message.told || message.gone {
		return
	}
	message.told = true

	inFront := b.service.inFront(server, notice.RoomID)
	if inFront && said.Thread == "" {
		return
	}
	title, where := strings.TrimSpace(said.SenderName), strings.TrimSpace(said.Name)
	if said.Direct && title != "" {
		where = ""
	}
	if title == "" && where == "" {
		// A banner that says nothing of whose it is would be an empty one.
		return
	}
	several := ""
	if said.Missed > 1 {
		several = b.service.banner(func(w BannerWords) string { return w.Missed }, nil)
	}
	b.raise(title, message.words, Target{
		Server:          server,
		Room:            notice.RoomID,
		Message:         said.Message,
		Thread:          said.Thread,
		Who:             b.service.signedInTo(server),
		HostedElsewhere: said.HostedElsewhere,
	}, How{
		Mention: said.Reason == "mention",
		Direct:  said.Direct,
		// Its thread may be open, or the interface has still to say what is.
		Beside:  inFront || b.service.settling(),
		Missed:  said.Missed,
		Several: several,
		Where:   where,
	}, !said.NoReply && message.words != "")
}

// noticeChanged is what became of a message somebody was told of. Words that are
// left out are none; only gone says that it is.
func (b *LiveBridge) noticeChanged(server string, data []byte) {
	if b.heard == nil {
		return
	}
	var change struct {
		RoomID  string `json:"roomId"`
		Payload struct {
			Message  string `json:"message"`
			Body     string `json:"body"`
			Sequence int64  `json:"sequence"`
			Gone     bool   `json:"gone"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(data, &change); err != nil || change.Payload.Message == "" {
		return
	}
	now := change.Payload
	if now.Gone {
		b.gone(server, change.RoomID, now.Message)
		return
	}
	b.says(server, change.RoomID, now.Message, now.Body, now.Sequence)
}

// gone passes on that a message there may be a banner about was deleted.
func (b *LiveBridge) gone(server, room, message string) {
	if b.heard != nil {
		b.heard.of(message).gone = true
	}
	b.notifier.Removed(server, room, message)
}

// says passes on that a message there may be a banner about says something else,
// unless later words of it were heard already.
func (b *LiveBridge) says(server, room, message, words string, sequence int64) {
	if b.heard != nil && !b.heard.of(message).says(words, sequence) {
		return
	}
	b.reworded(server, room, message, words)
}

func (b *LiveBridge) reworded(server, room, message, words string) {
	if body, hidden := b.service.bannerBody(server, words); !hidden {
		b.notifier.Edited(server, room, message, body)
	}
}
