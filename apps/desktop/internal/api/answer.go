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
		ErrMaybeSent is an answer that nobody can say arrived: the connection was
		lost on the way to a conversation another baraza hosts, which has nothing
		to recognise a second try by.
	*/
	ErrMaybeSent = errors.New("the answer may not have been sent")
)

// answerWithin is how long one try may take: a little over the half minute the
// server allows itself to finish an answer.
const answerWithin = 40 * time.Second

/*
Answer sends what was typed in answer to a message.

Tried once more if the connection was lost, with the same token, so that the
server can tell it already has it. A refusal is final, and what the server said
is left out of the error: the words may be another baraza's.
*/
//wails:ignore
func (s *Service) Answer(ctx context.Context, target Target, text string) error {
	body, err := json.Marshal(map[string]string{"body": text, "clientToken": uuid.New().String()})
	if err != nil {
		return err
	}

	path := messagePath(target) + "/answer"
	status, err := s.act(ctx, target, path, body)
	if target.HostedElsewhere {
		var dial *net.OpError
		neverLeft := errors.Is(err, ErrNotSignedIn) || errors.As(err, &dial) && dial.Op == "dial"
		if err != nil && !neverLeft || status >= http.StatusInternalServerError {
			return errors.Join(ErrMaybeSent, err)
		}
	} else if err != nil && !errors.Is(err, ErrNotSignedIn) {
		status, err = s.act(ctx, target, path, body)
	}
	return refusal(status, err)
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
	if target.Who == "" || s.signedInTo(target.Server) != target.Who {
		return 0, ErrNotSignedIn
	}
	s.mu.RLock()
	client := s.clients[target.Server]
	s.mu.RUnlock()
	if client == nil {
		return 0, ErrNotSignedIn
	}

	ctx, cancel := context.WithTimeout(ctx, answerWithin)
	defer cancel()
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
