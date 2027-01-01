package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"
)

/*
Signing in through a provider, from beginning to end.

It is for this application alone. A secret is made for it here, and the server
is told its hash and the port this listens at on this machine. The provider
returns to the server, which sends the browser on to that port with a code. Only
the code and the secret together are worth a session, and neither goes to the
window, or to anything that is written down.

One at a time: beginning another ends the one before.
*/

// providerWait is how long somebody has in the browser, which is how long the
// server gives them.
const providerWait = 10 * time.Minute

// What the window is told in place of the server's own word for what came of it.
const (
	// The time is up, as the server says it too.
	providerExpired = "expired"
	// Ended here: cancelled, or another begun in its place.
	providerCancelled = "cancelled"
	// The server is from before an application could be answered at a port.
	providerTooOld = "server-too-old"
	// There is nothing to open the address in, or it is not one to open.
	providerNoBrowser = "no-browser"
)

// providerSignIn is a sign-in through a provider that has not ended yet.
type providerSignIn struct {
	server   string
	verifier string
	// code is what the browser brought, once the server has asked something and
	// is waiting for the answer to it.
	code   string
	cancel context.CancelFunc
}

// ProviderReply is what somebody answers when the server asks something: whether
// to connect an account and its password, or what to call a new one.
type ProviderReply struct {
	Accept      *bool  `json:"accept,omitempty"`
	Password    string `json:"password,omitempty"`
	Username    string `json:"username,omitempty"`
	DisplayName string `json:"displayName,omitempty"`
}

func providerSaid(status string) Response {
	body, _ := json.Marshal(map[string]string{"status": status})
	return Response{Status: http.StatusOK, OK: true, Body: body}
}

/*
SignInThrough signs somebody in through one of the server's providers.

It opens the system browser and answers once the browser has come back, with
what the server says to that: that they are signed in, or a question, which
AnswerProvider replies to. A refusal by the server is an answer, as with Send.
*/
func (s *Service) SignInThrough(ctx context.Context, provider, next string) (Response, error) {
	ctx, cancel := context.WithTimeout(ctx, providerWait)
	defer cancel()

	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return Response{}, fmt.Errorf("read random bytes: %w", err)
	}
	mine := &providerSignIn{
		server: s.CurrentServer(), verifier: base64.RawURLEncoding.EncodeToString(secret), cancel: cancel,
	}
	s.replaceProvider(mine)

	response, err := s.signInThrough(ctx, mine, provider, next)
	switch {
	case err == nil && asksSomething(response):
		return response, nil
	case err == nil:
		// Ended by the server, even if it was being cancelled meanwhile.
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		response, err = providerSaid(providerExpired), nil
	case ctx.Err() != nil:
		response, err = providerSaid(providerCancelled), nil
	}
	s.endProvider(mine)
	return response, err
}

func (s *Service) signInThrough(
	ctx context.Context, mine *providerSignIn, provider, next string,
) (Response, error) {
	// This machine and no other, at whichever port is free.
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp4", "127.0.0.1:0")
	if err != nil {
		return Response{}, fmt.Errorf("listening for the browser: %w", err)
	}
	waiting := &providerWaiting{
		address: listener.Addr().String(), answered: make(chan Response, 1), failed: make(chan error, 1),
		exchange: func(code string) (Response, error) { return s.exchangeCode(ctx, mine, code) },
	}
	web := &http.Server{
		Handler: waiting, ReadHeaderTimeout: 10 * time.Second, MaxHeaderBytes: 16 << 10,
		// What it would write may hold an address, and so a code.
		ErrorLog: log.New(io.Discard, "", 0),
	}
	go func() { _ = web.Serve(listener) }()
	// The page that is being given is finished first.
	defer func() {
		closing, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		if web.Shutdown(closing) != nil {
			_ = web.Close()
		}
	}()

	_, port, _ := net.SplitHostPort(waiting.address)
	hash := sha256.Sum256([]byte(mine.verifier))
	started, err := s.sendTo(ctx, mine.server, Request{
		Method: http.MethodGet,
		Path: "api/auth/oauth/" + url.PathEscape(provider) + "/start?" + url.Values{
			"next": {next}, "port": {port}, "challenge": {base64.RawURLEncoding.EncodeToString(hash[:])},
		}.Encode(),
	})
	if err != nil || !started.OK {
		return started, err
	}
	var start struct {
		URL string `json:"url"`
		App bool   `json:"app"`
	}
	if json.Unmarshal(started.Body, &start) != nil || !start.App {
		// It would answer in the browser, and never here.
		return providerSaid(providerTooOld), nil
	}
	if s.openSignIn(start.URL) != nil {
		return providerSaid(providerNoBrowser), nil
	}

	select {
	case response := <-waiting.answered:
		return response, nil
	case err := <-waiting.failed:
		return Response{}, err
	case <-ctx.Done():
		return Response{}, ctx.Err()
	}
}

// exchangeCode gives the server a code and the secret of this sign-in.
func (s *Service) exchangeCode(ctx context.Context, mine *providerSignIn, code string) (Response, error) {
	response, err := s.finishProvider(ctx, mine, code, ProviderReply{})
	if err == nil && asksSomething(response) {
		s.mu.Lock()
		mine.code = code
		s.mu.Unlock()
	}
	return response, err
}

func (s *Service) finishProvider(
	ctx context.Context, mine *providerSignIn, code string, reply ProviderReply,
) (Response, error) {
	if s.CurrentServer() != mine.server {
		// Somebody has gone to another server, and is not signing in to this.
		mine.cancel()
		return providerSaid(providerCancelled), nil
	}
	body, err := json.Marshal(struct {
		ProviderReply
		Handle   string `json:"handle"`
		Verifier string `json:"verifier"`
	}{reply, code, mine.verifier})
	if err != nil {
		return Response{}, fmt.Errorf("writing the reply: %w", err)
	}
	return s.sendTo(ctx, mine.server, Request{
		Method: http.MethodPost, Path: "api/auth/oauth/finish", Body: body,
	})
}

/*
AnswerProvider replies to what the server asked at the end of SignInThrough. A
reply that is refused may be given again.
*/
func (s *Service) AnswerProvider(ctx context.Context, reply ProviderReply) (Response, error) {
	s.mu.RLock()
	mine := s.provider
	code := ""
	if mine != nil {
		code = mine.code
	}
	s.mu.RUnlock()
	if code == "" {
		return providerSaid(providerExpired), nil
	}

	response, err := s.finishProvider(ctx, mine, code, reply)
	if err == nil && response.OK && !asksSomething(response) {
		s.endProvider(mine)
	}
	return response, err
}

// CancelProvider ends a sign-in through a provider, if one is going on.
func (s *Service) CancelProvider() { s.replaceProvider(nil) }

func (s *Service) replaceProvider(next *providerSignIn) {
	s.mu.Lock()
	previous := s.provider
	s.provider = next
	s.mu.Unlock()
	if previous != nil {
		previous.cancel()
	}
}

// endProvider forgets a sign-in, unless another has taken its place.
func (s *Service) endProvider(mine *providerSignIn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.provider == mine {
		s.provider = nil
	}
}

func (r Response) word(field string) string {
	var fields map[string]json.RawMessage
	var word string
	if json.Unmarshal(r.Body, &fields) == nil {
		_ = json.Unmarshal(fields[field], &word)
	}
	return word
}

func asksSomething(r Response) bool {
	status := r.word("status")
	return r.OK && (status == "link-offered" || status == "new-account")
}

/*
providerWaiting answers the browser at the port.

Anything on this machine can ask there, so what it is asked is looked at first.
What has no code, or one that the server does not know together with this
application's secret, gets a page that says so, and the waiting goes on.
*/
type providerWaiting struct {
	address  string
	exchange func(code string) (Response, error)
	answered chan Response
	failed   chan error

	// One at a time, and none once it is over.
	mu   sync.Mutex
	over bool
}

func (p *providerWaiting) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	code := r.URL.Query().Get("code")
	if hash, err := base64.RawURLEncoding.DecodeString(code); err != nil || len(hash) != 32 ||
		r.Method != http.MethodGet || r.URL.Path != "/" || r.Host != p.address || !p.bring(code) {
		providerPage(w, http.StatusNotFound,
			"There is nothing here. Go back to Baraza and try again.",
			"Hakuna kitu hapa. Rudi kwenye Baraza ujaribu tena.")
		return
	}
	providerPage(w, http.StatusOK,
		"You can go back to Baraza.", "Unaweza kurudi kwenye Baraza.")
}

// bring exchanges a code, and says whether it was the one waited for.
func (p *providerWaiting) bring(code string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.over {
		return false
	}
	response, err := p.exchange(code)
	if err != nil {
		p.over = true
		p.failed <- err
		return true
	}
	// Any other refusal is for the person, in the window: it may be of the right
	// one, which no other will follow.
	if response.word("code") == "sign_in_unknown" {
		return false
	}
	p.over = true
	p.answered <- response
	return true
}

func providerPage(w http.ResponseWriter, status int, english, swahili string) {
	header := w.Header()
	header.Set("Content-Type", "text/html; charset=utf-8")
	header.Set("Cache-Control", "no-store")
	header.Set("Referrer-Policy", "no-referrer")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, providerPageStart+english+providerPageBetween+swahili+providerPageEnd)
}

const (
	providerPageStart = `<!doctype html><html lang="en"><meta charset="utf-8">` +
		`<meta name="viewport" content="width=device-width"><meta name="color-scheme" content="light dark">` +
		`<title>Baraza</title><body style="font:1.1rem system-ui;max-width:32rem;margin:20vh auto;padding:0 1rem">` +
		`<p>`
	providerPageBetween = `</p><p lang="sw">`
	providerPageEnd     = `</p></body></html>`
)
