package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"time"
	"uuid"

	"github.com/AnoRebel/baraza/server/internal/authz"
	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/guard"
	"github.com/AnoRebel/baraza/server/internal/rooms"
)

/*
scheduleInterval is how often due messages are looked for.

A minute rather than a second: somebody scheduling a message for tomorrow
morning does not care about the difference, and the query runs against an index
of exactly what is due, so a pass that finds nothing costs almost nothing.
*/
const scheduleInterval = time.Minute

/*
RunScheduled sends scheduled messages as they come due, until ctx ends.

Here rather than in the command, because a scheduled message is an ordinary
message sent late and what follows an ordinary message — the live frame,
notifications, search, webhooks, the other nodes — belongs to the server. Run
from the command, a scheduled message was stored and nothing else: nobody saw it
arrive, and nothing watching the channel heard of it.
*/
func (s *Server) RunScheduled(ctx context.Context) {
	ticker := time.NewTicker(scheduleInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			guard.Run(s.log, "scheduled messages", func() { s.DeliverScheduled(ctx) })
		}
	}
}

/*
DeliverScheduled makes one delivery pass, returning how many messages it sent.

Exported so a test can make a pass when it chooses rather than wait out the
interval.
*/
func (s *Server) DeliverScheduled(ctx context.Context) int {
	sent, err := s.rooms.DeliverDue(ctx, 50, s.scheduledDelivery(), s.log)
	if err != nil && ctx.Err() == nil {
		// Logged rather than fatal: a failed pass means a message goes out on
		// the next one, not that the server cannot serve.
		s.log.Error("scheduled delivery failed", slog.String("error", err.Error()))
	}
	if sent > 0 {
		s.log.Info("sent scheduled messages", "count", sent)
	}
	return sent
}

/*
scheduledDelivery is what sending a scheduled message is followed by.

One value for the timer and for somebody pressing "send now", so a message
sent early is followed by exactly what one sent on time would be.
*/
func (s *Server) scheduledDelivery() rooms.ScheduledDelivery {
	delivery := rooms.ScheduledDelivery{
		MayPost: s.mayStillPost,
		Sent: func(ctx context.Context, event dbgen.Event, row dbgen.ScheduledMessage) {
			// Reported now that others can read it, as the message it became.
			if len(row.FilterMatched) > 0 {
				sent := filterOutcome{Texts: append([]string{row.Body}, captionsOf(rooms.FilesIn(event.Content))...)}
				s.flagForReview(ctx, event.RoomID, event.ID, event.SenderAddress, row.FilterMatched, sent.Said())
			}
			s.afterMessage(ctx, event, row.Body, event.Sequence)
		},
	}
	if s.attachments != nil {
		delivery.Bind = s.attachments.Bind
		delivery.Describe = s.describeScheduledUploads
	}
	return delivery
}

/*
describeScheduledUploads describes the files of a scheduled message as it goes,
their captions held to the content filter as it is then: a caption can be
written up to that moment.

One the filter blocks was refused when the message was scheduled, and is refused
again to an author sending it at once, so this is a caption or a word list that
has changed since. Nobody is there to be told, and
an author would believe a message dropped now had been sent, so it goes with the
words masked, and is reported.
*/
func (s *Server) describeScheduledUploads(
	ctx context.Context,
	uploaderID, roomID uuid.UUID,
	ids []uuid.UUID,
) ([]rooms.FileRef, []string, error) {
	files, err := s.describeUploads(ctx, uploaderID, roomID, ids)
	if err != nil || len(files) == 0 {
		return nil, nil, err
	}
	filtered := s.judge(ctx, captionsOf(files)...)
	setCaptions(files, filtered.Texts)
	return files, filtered.Matched, nil
}

/*
mayStillPost asks, at send time, what posting directly would have asked.

What it says becomes the reason the sender sees beside the message that did
not go, so it is written for them rather than as a status code.
*/
func (s *Server) mayStillPost(ctx context.Context, roomID, senderID uuid.UUID) error {
	if s.authz != nil {
		permissions, err := s.authz.PermissionsFor(ctx, senderID)
		if err != nil {
			return err
		}
		if !permissions.AllowsChannel(authz.PermChannelPost, roomID).Allowed {
			return errors.New("you can no longer post in this channel")
		}
	}

	if s.moderation != nil {
		if s.moderation.IsBanned(ctx, roomID, senderID) {
			return errors.New("you are banned from this channel")
		}
		if s.moderation.IsPostingRestricted(ctx, senderID, roomID) {
			return errors.New("you could not post in this channel when it was due")
		}
	}

	return nil
}
