package httpapi

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/labstack/echo/v5"

	"github.com/AnoRebel/baraza/server/internal/cache"
	"github.com/AnoRebel/baraza/server/internal/oauth"
)

/*
Signing in through a provider somebody else runs.

Three steps, and the shape of them is dictated by where each half happens. The
start is an ordinary request from the client. The callback is a navigation from
the provider — it arrives at this server as a browser hitting a URL, with no way
to carry a JSON body or read one, so it answers with a redirect. The finish is
the client coming back to collect what the provider answered.

All three belong to one client. Whoever starts a sign-in keeps a secret for it,
and it ends where that secret is. A browser is given one in a cookie, which the
callback and the finish both ask for. An installed application keeps its own and
sends only the hash; its callback happens in the system browser, which is sent
on to the port the application listens at with a code, and the application
finishes with the code and the secret.

Nothing is decided before the finish. Until then there is no session, nothing is
attached to an account, and what is kept is what the provider said.
*/

// oauthStartPerAddress bounds how many sign-ins one caller may begin.
//
// Each start writes a row and each row costs a little until it expires. The
// allowance is generous because starting one is not an attempt at anything:
// people change their minds at the consent screen, and a phone that loses
// signal mid-flow starts again.
var oauthStartPerAddress = cache.RateLimit{
	Attempts: 20,
	Window:   10 * time.Minute,
}

// oauthCallbackPerAddress bounds guessing at state values. Unlike starting, a
// wrong callback is always either a mistake or an attempt, so this is tight.
var oauthCallbackPerAddress = cache.RateLimit{
	Attempts:     20,
	Window:       10 * time.Minute,
	LockoutAfter: 10 * time.Minute,
}

type oauthStartResponse struct {
	// URL is where the client sends the person: a browser navigates to it, the
	// desktop client opens it in the system browser.
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expiresAt"`
	// App says that the sign-in comes back to the port that was asked for, so
	// an installed application knows that it is worth waiting there.
	App bool `json:"app,omitempty"`
}

// signInCookiePrefix begins the name of the cookie a browser keeps for each
// sign-in it has begun. One each, so that two tabs do not take one another's.
const signInCookiePrefix = "baraza_signin_"

/*
signInCookie is how those names begin here, and the part of the server they are
sent to.

Over HTTPS the name is one that a browser takes from this host alone, for the
whole of it. Over plain HTTP it takes no such name, and the cookie is sent only
where it is read.
*/
func (s *Server) signInCookie() (prefix, path string) {
	if s.config.SecureCookies && strings.HasPrefix(s.oauthCallbackURL(), "https://") {
		return "__Host-" + signInCookiePrefix, "/"
	}
	return signInCookiePrefix, "/api/auth/oauth"
}

// maxSignInCookies is how many of them are looked at, which is more than a
// browser may begin in the time they last.
const maxSignInCookies = 64

/*
handleOAuthStart begins a sign-in through a provider.

An installed application names the port it listens at and the S256 challenge of
a secret it keeps. Without those it is a browser, which is given a cookie.
*/
func (s *Server) handleOAuthStart(c *echo.Context) error {
	if err := s.mayStartOAuth(c); err != nil {
		return err
	}

	/*
		Somebody already signed in is adding a provider to their account, not
		signing in. That is for a person to do, and not for a program with a
		token of theirs.
	*/
	if _, program := currentAPIToken(c); program {
		return echo.NewHTTPError(http.StatusForbidden, "a token cannot add a way to sign in")
	}
	var userID *uuid.UUID
	if user, ok := currentUser(c); ok {
		id := user.ID
		userID = &id
	}

	provider, next := c.Param("provider"), s.safeRedirect(c.QueryParam("next"))

	if c.QueryParams().Has("port") || c.QueryParams().Has("challenge") {
		collector, err := appCollector(c.QueryParam("port"), c.QueryParam("challenge"))
		if err != nil {
			return err
		}
		start, err := s.beginOAuth(c, provider, next, userID, collector)
		if err != nil {
			return err
		}
		return c.JSON(http.StatusOK, oauthStartResponse{URL: start.URL, ExpiresAt: start.ExpiresAt, App: true})
	}

	// The desktop application before it listened at a port names itself by
	// nothing but this, and is told before it opens a browser for nothing.
	if strings.HasPrefix(c.Request().UserAgent(), "Go-http-client/") {
		return echo.NewHTTPError(http.StatusBadRequest,
			"this version of Baraza cannot sign in this way; install the latest one and try again")
	}

	/*
		Begun at the canonical address, which is where the provider returns to.

		A cookie given here would not be there, so the browser goes through that
		address first and is given it on the way. Only for signing in: somebody
		adding a provider is signed in here and not there.
	*/
	if userID == nil && s.reachedElsewhere(c) {
		address := strings.TrimSuffix(s.oauthCallbackURL(), "/callback") + "/" + url.PathEscape(provider) + "/begin"
		if next != "" {
			address += "?next=" + url.QueryEscape(next)
		}
		return c.JSON(http.StatusOK, oauthStartResponse{
			URL: address, ExpiresAt: time.Now().Add(oauth.AuthorizationLifetime),
		})
	}

	start, err := s.beginInBrowser(c, provider, next, userID)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, oauthStartResponse{URL: start.URL, ExpiresAt: start.ExpiresAt})
}

/*
handleOAuthBegin is the start as a page: it gives the browser its cookie and
sends it straight on to the provider.

For a sign-in begun at another address of this server. It only ever signs
somebody in; whoever is signed in here already goes where they were going.
*/
func (s *Server) handleOAuthBegin(c *echo.Context) error {
	if err := s.mayStartOAuth(c); err != nil {
		return err
	}
	next := s.safeRedirect(c.QueryParam("next"))
	if _, ok := currentUser(c); ok {
		if next == "" {
			next = "/"
		}
		return c.Redirect(http.StatusFound, next)
	}
	start, err := s.beginInBrowser(c, c.Param("provider"), next, nil)
	if err != nil {
		return err
	}
	return c.Redirect(http.StatusFound, start.URL)
}

// mayStartOAuth refuses where there are no providers, and at the limit.
func (s *Server) mayStartOAuth(c *echo.Context) error {
	if s.oauth == nil || !s.oauth.Enabled() {
		return echo.NewHTTPError(http.StatusNotFound, "this server does not sign people in through other services")
	}
	return withinRate(c, s.limiter.Allow, "oauth:start:", oauthStartPerAddress)
}

func (s *Server) beginOAuth(
	c *echo.Context, provider, next string, userID *uuid.UUID, collector oauth.Collector,
) (oauth.Start, error) {
	start, err := s.oauth.Begin(c.Request().Context(), provider, s.oauthCallbackURL(), next, userID, collector)
	if errors.Is(err, oauth.ErrUnknownProvider) {
		return oauth.Start{}, echo.NewHTTPError(http.StatusNotFound, "this server does not offer that sign-in provider")
	}
	return start, err
}

// beginInBrowser begins a sign-in and gives the browser what it finishes with.
func (s *Server) beginInBrowser(
	c *echo.Context, provider, next string, userID *uuid.UUID,
) (oauth.Start, error) {
	secret, err := randomHandle()
	if err != nil {
		return oauth.Start{}, err
	}
	start, err := s.beginOAuth(c, provider, next, userID, oauth.Collector{Hash: hashHandle(secret)})
	if err != nil {
		return oauth.Start{}, err
	}
	return start, s.giveSignInCookie(c, secret)
}

/*
appCollector reads what an installed application finishes its sign-in with.

Only the port is its to choose. The browser is always sent to this same
machine, and never to a port that the system keeps for itself.
*/
func appCollector(port, challenge string) (oauth.Collector, error) {
	refused := echo.NewHTTPError(http.StatusBadRequest, "this sign-in cannot be started")
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil || number < 1024 {
		return oauth.Collector{}, refused
	}
	hash, err := base64.RawURLEncoding.Strict().DecodeString(challenge)
	if err != nil || len(hash) != sha256.Size {
		return oauth.Collector{}, refused
	}
	listening := int32(number)
	return oauth.Collector{Hash: hash, AppPort: &listening}, nil
}

/*
giveSignInCookie gives a browser the secret of a sign-in it has begun.

Lax, because coming back from the provider is a navigation from another site.
It lasts as long as the sign-in can: the time at the provider, the time to come
back from it, and the time there is to answer a question.
*/
func (s *Server) giveSignInCookie(c *echo.Context, secret string) error {
	name, err := randomHandle()
	if err != nil {
		return err
	}
	prefix, _ := s.signInCookie()
	s.setSignInCookie(c, prefix+name[:12], secret,
		int((oauth.AuthorizationLifetime + outcomeLifetime + questionLifetime).Seconds()))
	return nil
}

func (s *Server) setSignInCookie(c *echo.Context, name, value string, maxAgeSeconds int) {
	_, path := s.signInCookie()
	http.SetCookie(c.Response(), &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     path,
		HttpOnly: true,
		Secure:   s.config.SecureCookies,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   maxAgeSeconds,
	})
}

// signInSecrets is the hash of every sign-in secret a browser sent, with the
// name of the cookie each came in beside it.
func (s *Server) signInSecrets(c *echo.Context) (hashes [][]byte, names []string) {
	prefix, _ := s.signInCookie()
	for _, cookie := range c.Request().Cookies() {
		if strings.HasPrefix(cookie.Name, prefix) && len(names) < maxSignInCookies {
			hashes = append(hashes, hashHandle(cookie.Value))
			names = append(names, cookie.Name)
		}
	}
	return hashes, names
}

/*
handleOAuthCallback receives the provider's decision.

It answers with a redirect rather than JSON because what arrives here is a
browser navigating, not a client calling: whatever it returns is rendered as a
page. So it keeps what the provider said, and sends the browser to the client
with a handle to collect it by.

A callback that matches no sign-in begun in this browser is told that it has
expired, whatever the reason, and the provider is not asked about it.

Nothing about the outcome travels in that URL — not whether an account matched,
not the email the provider asserted. Query strings end up in history, in
referrers and in proxy logs, and "there is already an account with this address"
is not something to write into all three.
*/
func (s *Server) handleOAuthCallback(c *echo.Context) error {
	if s.oauth == nil || !s.oauth.Enabled() {
		return echo.NewHTTPError(http.StatusNotFound, "this server does not sign people in through other services")
	}
	if err := withinRate(c, s.limiter.Allow, "oauth:callback:", oauthCallbackPerAddress); err != nil {
		return err
	}

	ctx := c.Request().Context()
	state, code, refusal := c.QueryParam("state"), c.QueryParam("code"), c.QueryParam("error")
	if state == "" || (code == "" && refusal == "") {
		return s.tellExpired(c)
	}

	held, _ := s.signInSecrets(c)
	began, err := s.oauth.Take(ctx, state, held)
	if errors.Is(err, oauth.ErrAuthorizationInvalid) {
		return s.tellExpired(c)
	}
	if err != nil {
		return err
	}

	outcome := parkedDetail{RedirectTo: began.RedirectTo}
	if began.UserID != nil {
		outcome.BeganBy = began.UserID.String()
	}

	// The provider refused, or the person declined at the consent screen.
	// Neither is an error here: they are told, and the sign-in simply did not
	// happen.
	if refusal != "" {
		s.log.Info("a sign-in was declined at the provider", "error", refusal)
		return s.finishAtClient(c, began, outcomeDeclined, outcome)
	}

	outcome.Identity, err = s.oauth.Exchange(ctx, began, code, s.oauthCallbackURL())
	if errors.Is(err, oauth.ErrProviderRefused) || errors.Is(err, oauth.ErrUnknownProvider) {
		s.log.Warn("a sign-in through a provider could not be completed", "error", err)
		return s.finishAtClient(c, began, outcomeFailed, outcome)
	}
	if err != nil {
		return err
	}
	return s.finishAtClient(c, began, outcomeAnswered, outcome)
}

// oauthCallbackURL is where providers are told to return to.
//
// Built from the canonical address rather than the request, because the value
// must match what was registered with the provider exactly, and because taking
// it from a header would let a caller choose where the code is delivered.
func (s *Server) oauthCallbackURL() string {
	base := strings.TrimSuffix(s.config.CanonicalAddress, "/")
	if base == "" {
		return "/api/auth/oauth/callback"
	}
	if !strings.Contains(base, "://") {
		base = "https://" + base
	}
	return base + "/api/auth/oauth/callback"
}

// reachedElsewhere says whether a request came to another name than the one
// providers return to. By the name alone, which is what a cookie goes by.
func (s *Server) reachedElsewhere(c *echo.Context) bool {
	canonical, err := url.Parse(s.oauthCallbackURL())
	if err != nil || canonical.Hostname() == "" {
		return false
	}
	here := url.URL{Host: c.Request().Host}
	return !strings.EqualFold(canonical.Hostname(), here.Hostname())
}

/*
safeRedirect keeps a "where to go afterwards" from becoming an open redirect.

Only a path within this application is allowed. Anything absolute, anything
protocol-relative, anything that is not plainly a path here becomes the default,
because the one thing this value must not do is send somebody from a page
carrying this server's name to somewhere else that looks like it.

Checked when the sign-in starts rather than when it finishes, so a row that
exists is a row that is safe to act on.
*/
func (s *Server) safeRedirect(next string) string {
	next = strings.TrimSpace(next)
	if next == "" {
		return ""
	}
	// "//host" is protocol-relative and goes off-site; "/\host" is the same
	// trick with the other slash, which some parsers normalise.
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.HasPrefix(next, "/\\") {
		return ""
	}
	parsed, err := url.Parse(next)
	if err != nil || parsed.IsAbs() || parsed.Host != "" {
		return ""
	}
	return parsed.EscapedPath() + optionalQuery(parsed)
}

func optionalQuery(parsed *url.URL) string {
	if parsed.RawQuery == "" {
		return ""
	}
	return "?" + parsed.RawQuery
}
