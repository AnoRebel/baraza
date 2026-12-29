package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"
	"uuid"
)

/*
Acting on a notification without opening the application.

To the baraza the notification came from, which may not be the one on screen,
and only as the person it was shown to: it may be pressed long after, when
somebody else is at this machine.

None of it is offered to the webview, which has its own way to do all three.
*/

var (
	// ErrNotSignedIn is what acting reports when the person a notification was
	// for is not signed in to its baraza now.
	ErrNotSignedIn = errors.New("that person is not signed in there")

	// ErrSignedOut is the same where they signed out themselves, and so want
	// nothing of theirs kept here.
	ErrSignedOut = fmt.Errorf("they signed out: %w", ErrNotSignedIn)

	/*
		ErrMaybeSent is an answer that nobody can say arrived: a connection was
		lost, or something gave up, after it had left.
	*/
	ErrMaybeSent = errors.New("the answer may not have been sent")

	/*
		ErrNotThere is a baraza answering that it has no such thing: the message
		or the conversation is gone, or the baraza is too old to know of what was
		asked.
	*/
	ErrNotThere = errors.New("there is no such thing there")

	// errNeverLeft is a request that was certainly not received.
	errNeverLeft = errors.New("the request was not made")
)

// answerWithin is how long one try may take: a little over the half minute the
// server allows itself to finish an answer.
const answerWithin = 40 * time.Second

/*
Answer sends what was typed in answer to a message, having written it down.

Tried once more if the connection was lost, with the same token, so that the
server can tell it already has it. Not where another baraza hosts the
conversation, which has nothing to recognise a second try by. A refusal is
final, and what the server said is left out of the error: the words may be
another baraza's.
*/
//wails:ignore
func (s *Service) Answer(ctx context.Context, target Target, text string) error {
	target.Who = s.nowAt(target.Server, target.Who)
	if s.hasLeft(target.Server, target.Who) {
		return ErrSignedOut
	}
	token := uuid.New().String()
	body, err := json.Marshal(map[string]string{"body": text, "clientToken": token})
	if err != nil {
		return err
	}
	s.unsent.add(UnsentReply{
		Token: token, Who: target.Who, Server: target.Server, Room: target.Room, Thread: target.Thread,
		Text: text, State: answerSending,
	})
	defer s.unsent.cutShort(token)

	path := messagePath(target) + "/answer"
	response, err := s.act(ctx, target, path, body)
	maybe := mayHaveArrived(response, err)
	if err != nil && !errors.Is(err, ErrNotSignedIn) && !target.HostedElsewhere {
		response, err = s.act(ctx, target, path, body)
		maybe = maybe || mayHaveArrived(response, err)
	}

	// What a server says both when the one hosting the conversation refused, and
	// when that one was not heard from in time.
	maybe = maybe || target.HostedElsewhere && response.Status == http.StatusConflict

	switch err = refusal(response, err); {
	case err == nil && isMessage(response):
		s.unsent.drop(func(reply UnsentReply) bool { return reply.Token == token })
		return nil
	case maybe:
		err = errors.Join(ErrMaybeSent, err)
		s.unsent.settle(token, answerUnsure)
	default:
		s.unsent.settle(token, answerFailed)
	}
	// They may have signed out while it was on its way.
	if s.hasLeft(target.Server, target.Who) {
		s.unsent.drop(func(reply UnsentReply) bool { return reply.Token == token })
		err = errors.Join(err, ErrSignedOut)
	}
	return err
}

/*
isMessage reports whether a server gave back the message it made, which is all
that says it has one. Something in between may say yes to anything.
*/
func isMessage(response Response) bool {
	var message struct {
		ID string `json:"id"`
	}
	return response.Status == http.StatusCreated &&
		json.Unmarshal(response.Body, &message) == nil && message.ID != ""
}

// mayHaveArrived reports whether an answer that is not known to have been sent
// may have been. Only a refusal, or never having left, says that it was not.
func mayHaveArrived(response Response, err error) bool {
	if err != nil {
		var dial *net.OpError
		neverLeft := errors.Is(err, errNeverLeft) || errors.As(err, &dial) && dial.Op == "dial"
		return !neverLeft
	}
	if response.Leads != nil && response.Status != http.StatusSeeOther {
		return false
	}
	return response.Status < http.StatusBadRequest || response.Status >= http.StatusInternalServerError
}

// Seen marks what is up to a message as read.
//
//wails:ignore
func (s *Service) Seen(ctx context.Context, target Target) error {
	return refusal(s.act(ctx, target, messagePath(target)+"/seen", nil))
}

// Decline stops a call ringing, here and on this person's other devices.
//
//wails:ignore
func (s *Service) Decline(ctx context.Context, target Target) error {
	return refusal(s.act(ctx, target, roomPath(target)+"/call/decline", nil))
}

func roomPath(target Target) string { return "/api/rooms/" + url.PathEscape(target.Room) }

func messagePath(target Target) string {
	return roomPath(target) + "/messages/" + url.PathEscape(target.Message)
}

// act posts to the notification's own baraza, as the person it was for.
func (s *Service) act(ctx context.Context, target Target, path string, body json.RawMessage) (Response, error) {
	ctx, cancel := context.WithTimeout(ctx, answerWithin)
	defer cancel()
	client, err := s.sessionOf(ctx, target.Server, target.Who)
	if err != nil {
		return Response{}, errors.Join(errNeverLeft, err)
	}
	return send(ctx, client, target.Server, Request{Method: http.MethodPost, Path: path, Body: body})
}

// refusal turns an answer that is not a yes into an error.
func refusal(response Response, err error) error {
	if err == nil && !response.OK {
		err = fmt.Errorf("the server answered %d", response.Status)
		if response.Status == http.StatusNotFound || response.Status == http.StatusMethodNotAllowed {
			err = errors.Join(err, ErrNotThere)
		}
	}
	return err
}
