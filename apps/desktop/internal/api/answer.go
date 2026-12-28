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

	/*
		ErrMaybeSent is an answer that nobody can say arrived: a connection was
		lost, or something gave up, after it had left.
	*/
	ErrMaybeSent = errors.New("the answer may not have been sent")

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
	token := uuid.New().String()
	body, err := json.Marshal(map[string]string{"body": text, "clientToken": token})
	if err != nil {
		return err
	}
	s.unsent.add(UnsentReply{
		Token: token, Who: target.Who, Server: target.Server, Room: target.Room, Thread: target.Thread,
		Text: text, State: answerSending,
	})

	path := messagePath(target) + "/answer"
	status, err := s.act(ctx, target, path, body)
	maybe := mayHaveArrived(status, err)
	if err != nil && !errors.Is(err, ErrNotSignedIn) && !target.HostedElsewhere {
		status, err = s.act(ctx, target, path, body)
		maybe = maybe || mayHaveArrived(status, err)
	}

	switch err = refusal(status, err); {
	case err == nil:
		s.unsent.drop(func(reply UnsentReply) bool { return reply.Token == token })
		return nil
	case maybe:
		s.unsent.settle(token, answerUnsure)
		return errors.Join(ErrMaybeSent, err)
	}
	s.unsent.settle(token, answerFailed)
	return err
}

// mayHaveArrived reports whether a request that did not succeed may still have
// been acted on.
func mayHaveArrived(status int, err error) bool {
	if err != nil {
		var dial *net.OpError
		neverLeft := errors.Is(err, errNeverLeft) || errors.As(err, &dial) && dial.Op == "dial"
		return !neverLeft
	}
	return status >= http.StatusInternalServerError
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
func (s *Service) act(ctx context.Context, target Target, path string, body json.RawMessage) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, answerWithin)
	defer cancel()
	client, err := s.sessionOf(ctx, target.Server, target.Who)
	if err != nil {
		return 0, errors.Join(errNeverLeft, err)
	}
	response, err := send(ctx, client, target.Server, Request{Method: http.MethodPost, Path: path, Body: body})
	return response.Status, err
}

// refusal turns an answer that is not a yes into an error.
func refusal(status int, err error) error {
	if err == nil && (status < 200 || status >= 300) {
		err = fmt.Errorf("the server answered %d", status)
	}
	return err
}
