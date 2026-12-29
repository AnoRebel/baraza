package updater

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/AnoRebel/baraza/apps/desktop/internal/buildinfo"
	"github.com/AnoRebel/baraza/apps/desktop/internal/guard"
	"github.com/AnoRebel/baraza/apps/desktop/internal/whatsnew"
	wails "github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/endpoint"
)

/*
The updater, as the interface sees it.

Everything above this is written so nothing installs itself: checking says what
exists, downloading prepares it, and installing happens when somebody says so.
The three are separate methods for that reason rather than for tidiness.
*/

// State is what the interface shows about updates.
type State struct {
	// Enabled is false where this build cannot check for updates at all.
	Enabled bool `json:"enabled"`
	// SelfUpdate is whether this copy can replace itself. When it cannot, it
	// is still told of updates, and given the release page.
	SelfUpdate bool `json:"selfUpdate"`
	// NotSelf is why it cannot, in words.
	NotSelf string `json:"notSelf,omitempty"`
	// Current is the version running now.
	Current string `json:"current"`
	// Available is the newest version found, or empty.
	Available string `json:"available,omitempty"`
	// Ready is true once an update has been downloaded and verified.
	Ready bool `json:"ready"`
	// Checking is true while a check is in flight.
	Checking bool `json:"checking"`
	// Problem is what went wrong with the last attempt, in words.
	Problem string `json:"problem,omitempty"`
	// News is what is new in it and in every version since the one running,
	// newest first. Empty where the words could not be had or trusted.
	News []whatsnew.Version `json:"news,omitempty"`
	// Offer is true while somebody is to be asked about it.
	Offer bool `json:"offer"`
}

const (
	// checkWait is how long the feed may take to say what is newest. Checks go
	// one at a time, so one that never ended would be the last.
	checkWait = time.Minute
	// wordsWait is how long the words may keep an offer waiting.
	wordsWait = 5 * time.Second
	// stallWait is how long a download may bring nothing. How long it takes in
	// all has no limit: a slow link is not a broken one.
	stallWait = time.Minute
	// settleTime is left alone after starting: an application's first seconds
	// belong to showing somebody their messages, not to a request about itself.
	settleTime = 30 * time.Second
	// askAgainAfter is how long "Later" is.
	askAgainAfter = 24 * time.Hour
)

/*
Service holds the updater's state for the life of the application.

One per application: two would check twice and could both be downloading the
same release. Wails' updater does the checking, downloading, verifying,
swapping and restarting; this decides when, and says how it went.
*/
type Service struct {
	manifestURL string
	publicKey   []byte
	store       *Store
	wails       *wails.Updater

	// Eligibility says whether this copy can replace itself; a field so tests
	// can say either.
	Eligibility func() (bool, string)
	// Offered is told once of each offer, with its version. Set before Start,
	// by whoever can tell somebody.
	Offered func(version string)

	client *http.Client
	// changed wakes the schedule when the settings are saved.
	changed chan struct{}
	// checks lets one check happen at a time.
	checks sync.Mutex
	// downloads holds what the one download at a time takes.
	downloads chan struct{}

	mu    sync.RWMutex
	state State
	// offered is the version last offered, which is the one an answer is about:
	// a check may have found another since.
	offered string
	// byHand is whether the offer open now is one that somebody asked for.
	byHand bool
	// fetched is the version last downloaded, or being downloaded.
	fetched string
	/*
		putOffAt is when somebody last said "Later", by the clock on the wall:
		the other one stops while a laptop sleeps. Not kept across a restart,
		since the next start asks again however soon it comes.
	*/
	putOffAt time.Time
}

/*
NewService builds the updater: the signed manifest it reads, and the public
key every update must be signed with. Built into the application, so whoever
can change a release still cannot sign one.
*/
func NewService(manifestURL string, publicKey []byte, settingsPath string) *Service {
	return &Service{
		manifestURL: manifestURL,
		publicKey:   publicKey,
		store:       OpenStore(settingsPath),
		Eligibility: CanSelfUpdate,
		client:      httpClient(manifestURL),
		changed:     make(chan struct{}, 1),
		downloads:   make(chan struct{}, 1),
		state:       State{Current: buildinfo.Version},
	}
}

/*
Use hands over the application's updater, once the application exists.

No window of Wails' own: the interface shows this, and nothing is installed
that somebody there did not ask for.
*/
func (s *Service) Use(updater *wails.Updater) error {
	if len(s.publicKey) == 0 {
		return errors.New("no update signing key")
	}
	source, err := endpoint.New(endpoint.Config{URL: s.manifestURL, HTTPClient: s.client})
	if err != nil {
		return err
	}
	if err := updater.Init(wails.Config{
		CurrentVersion: buildinfo.Version,
		Providers:      []wails.Provider{noted{source, s.fetching}},
		PublicKey:      s.publicKey,
		Window:         wails.WindowNone,
	}); err != nil {
		return err
	}
	self, why := s.Eligibility()
	s.mu.Lock()
	s.wails = updater
	s.state.Enabled = true
	s.state.SelfUpdate, s.state.NotSelf = self, why
	s.mu.Unlock()
	return nil
}

var errStalled = errors.New("the download stopped arriving")

/*
noted says which version is about to be downloaded, and ends a download that
has stopped arriving.

Wails downloads whatever its own last check found, and restarts into whatever
it last downloaded, naming neither. Only here is it certain which that is.

A connection can stay up with nothing coming through it. Downloads go one at a
time and the schedule waits for its own, so one like that would be the last.
*/
type noted struct {
	wails.Provider
	fetching func(version string)
}

func (n noted) Download(ctx context.Context, release *wails.Release, to io.Writer, progress func(written, total int64)) error {
	n.fetching(release.Version)
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stalled := time.AfterFunc(stallWait, func() { cancel(errStalled) })
	defer stalled.Stop()

	err := n.Provider.Download(ctx, release, to, func(written, total int64) {
		stalled.Reset(stallWait)
		progress(written, total)
	})
	if err != nil && errors.Is(context.Cause(ctx), errStalled) {
		return errStalled
	}
	return err
}

// fetching notes a download that has begun. What was ready before it is gone.
func (s *Service) fetching(version string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fetched = version
	s.state.Ready = false
}

/*
httpClient bounds connecting and waiting for headers, not the whole request:
a whole-request limit would cut off a large download on a slow link. A
missing manifest is an error, so a release without one reads as a failed
check rather than as being up to date.

A release may lie anywhere, but where the list of them is read over https so is
everything else, whether the list names it or something leads there.
*/
func httpClient(manifestURL string) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: 30 * time.Second}).DialContext
	transport.ResponseHeaderTimeout = 30 * time.Second
	return &http.Client{Transport: notFoundIsError{transport, strings.HasPrefix(manifestURL, "https://")}}
}

type notFoundIsError struct {
	base   http.RoundTripper
	secure bool
}

func (t notFoundIsError) RoundTrip(r *http.Request) (*http.Response, error) {
	if t.secure && r.URL.Scheme != "https" {
		return nil, fmt.Errorf("%s is not https", r.URL.Host)
	}
	response, err := t.base.RoundTrip(r)
	if err == nil && response.StatusCode == http.StatusNotFound {
		_ = response.Body.Close()
		return nil, fmt.Errorf("%s: not found", r.URL)
	}
	return response, err
}

// UpdateState reports what the interface should show.
func (s *Service) UpdateState() State {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state
}

// UpdateSettings reports when this looks for updates.
func (s *Service) UpdateSettings() Settings {
	return s.store.Settings()
}

// SetUpdateSettings records a change, refusing what it cannot use. What it
// changes about when to check holds from now on, not from the next start: with
// "only when I ask", an offer nobody asked for is taken back.
func (s *Service) SetUpdateSettings(settings Settings) error {
	err := s.store.Save(settings)
	s.mu.Lock()
	if s.store.Settings().Every == NeverCheck && !s.byHand {
		s.state.Offer = false
	}
	s.mu.Unlock()
	select {
	case s.changed <- struct{}{}:
	default: // Already woken, and it reads the settings when it gets there.
	}
	return err
}

// ready is the updater, or why there is none to use.
func (s *Service) ready() (*wails.Updater, string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.wails == nil {
		return nil, "This build cannot check for updates; download a new version from the releases page."
	}
	return s.wails, ""
}

// installable is the updater, if this copy can replace itself with what it
// downloads: there is no point downloading what cannot be installed.
func (s *Service) installable() (*wails.Updater, string) {
	updater, problem := s.ready()
	if updater == nil {
		return nil, problem
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.state.SelfUpdate {
		return nil, "This copy cannot update itself (" + s.state.NotSelf + "); download the new version from the releases page."
	}
	return updater, ""
}

/*
CheckForUpdate asks the feed what the newest release is, and whether its
signature proves it ours. Somebody asked, so what it finds is offered even
where it was skipped or put off.

Returns the state rather than an error for an ordinary failure: a feed that
could not be reached is something to tell somebody quietly, not an exception
for the interface to handle.
*/
func (s *Service) CheckForUpdate(ctx context.Context) State {
	if s.check(ctx) {
		s.offer(true)
	}
	return s.UpdateState()
}

// check asks the feed, and reports whether there is a newer version.
func (s *Service) check(ctx context.Context) bool {
	s.checks.Lock()
	defer s.checks.Unlock()

	updater, problem := s.ready()
	s.mu.Lock()
	if updater == nil {
		defer s.mu.Unlock()
		s.state.Problem = problem
		return false
	}
	s.state.Checking = true
	s.state.Problem = ""
	s.mu.Unlock()

	release, err := checkWithin(ctx, updater)
	var news []whatsnew.Version
	if err == nil && release != nil {
		news = s.news(ctx, release.Version)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.Checking = false
	if err != nil {
		s.state.Problem = err.Error()
		return false
	}
	s.store.MarkChecked(time.Now())
	if release == nil {
		s.state.Available, s.state.News = "", nil
		s.state.Ready, s.state.Offer = false, false
		// Whatever was put off is installed by now, or withdrawn.
		if settings := s.store.Settings(); settings.PutOff != "" {
			s.store.Answer("", settings.Skipped)
		}
		return false
	}
	if release.Version != s.state.Available {
		// What was downloaded and what was offered are another version.
		s.state.Ready, s.state.Offer = false, false
	}
	s.state.Available = release.Version
	s.state.News = news
	return true
}

func checkWithin(ctx context.Context, updater *wails.Updater) (*wails.Release, error) {
	ctx, cancel := context.WithTimeout(ctx, checkWait)
	defer cancel()
	return updater.Check(ctx)
}

/*
news is what is new in a version and in those before it since ours, from the
file beside the manifest.

Nothing where that cannot be had, soon and signed: a version is worth offering
without words, and not worth a problem on screen. Nothing either where the file
has no words for this very version, as an old one served again has not: the
words of another would then pass for its own.
*/
func (s *Service) news(ctx context.Context, version string) []whatsnew.Version {
	ctx, cancel := context.WithTimeout(ctx, wordsWait)
	defer cancel()

	address, err := url.Parse(s.manifestURL)
	if err != nil {
		return nil
	}
	address = address.ResolveReference(&url.URL{Path: "baraza-whats-new.json"})
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address.String(), nil)
	if err != nil {
		return nil
	}
	response, err := s.client.Do(request)
	if err != nil {
		return nil
	}
	defer func() { _ = response.Body.Close() }()
	// One byte more than is allowed, for Open to refuse.
	file, err := io.ReadAll(io.LimitReader(response.Body, whatsnew.MaxSize+1))
	if err != nil {
		return nil
	}
	all, err := whatsnew.Open(file, s.publicKey)
	if err != nil {
		return nil
	}
	news := whatsnew.Between(all, buildinfo.Version, version)
	if !slices.ContainsFunc(news, func(v whatsnew.Version) bool { return v.Version == version }) {
		return nil
	}
	return news
}

/*
offer has somebody asked about the version found, unless they are being asked
already or, where nobody checked by hand, they said they would rather not be.
*/
func (s *Service) offer(byHand bool) {
	s.mu.Lock()
	version := s.state.Available
	if s.state.Offer && byHand {
		s.byHand = true // Asked for now, however it came.
	}
	if version == "" || s.state.Offer || (!byHand && s.unwanted(version)) {
		s.mu.Unlock()
		return
	}
	s.state.Offer = true
	s.offered, s.byHand = version, byHand
	s.mu.Unlock()

	if s.Offered != nil {
		s.Offered(version)
	}
}

// unwanted reports whether somebody chose not to hear of a version by itself,
// now. Called with the state locked.
func (s *Service) unwanted(version string) bool {
	settings := s.store.Settings()
	return settings.Every == NeverCheck ||
		settings.Skipped == version ||
		settings.PutOff == version && !asksAgain(s.putOffAt, time.Now())
}

// asksAgain reports whether "Later" is over. A clock put back since then is no
// reason to wait for it to catch up.
func asksAgain(putOffAt, now time.Time) bool {
	waited := now.Sub(putOffAt)
	return waited < 0 || waited >= askAgainAfter
}

// LaterUpdate puts off a version until tomorrow or the next start, whichever is
// first. An answer about any but the one offered came too late, and is ignored.
func (s *Service) LaterUpdate(version string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if version == "" || version != s.offered {
		return
	}
	s.state.Offer = false
	s.putOffAt = time.Now().Round(0)
	s.store.Answer(version, "")
}

// SkipUpdate keeps quiet about a version until there is a newer one, with the
// same care for which was offered.
func (s *Service) SkipUpdate(version string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if version == "" || version != s.offered {
		return
	}
	s.state.Offer = false
	s.store.Answer("", version)
}

/*
DownloadUpdate fetches the release found by the last check and holds it to
the digest its signature vouches for.

Separate from installing, so somebody can have it ready without having agreed
to replace what they are running. Where a download is under way already, begun
by itself or from another page, this waits for it instead of failing, for as
long as whoever asked does.
*/
func (s *Service) DownloadUpdate(ctx context.Context) State {
	updater, problem := s.installable()
	if updater == nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.state.Problem = problem
		return s.state
	}

	select {
	case s.downloads <- struct{}{}:
	case <-ctx.Done():
		return s.UpdateState()
	}
	defer func() { <-s.downloads }()
	if state := s.UpdateState(); state.Ready {
		return state
	}
	err := updater.DownloadAndInstall(ctx)

	s.mu.Lock()
	defer s.mu.Unlock()
	if errors.Is(err, wails.ErrNoPendingRelease) {
		s.state.Problem = "There is nothing to download; check for an update first."
		return s.state
	}
	if err != nil {
		s.state.Problem = err.Error()
		s.state.Ready = false
		return s.state
	}
	// A newer version may have been found meanwhile, and this is not it.
	s.state.Ready = s.fetched == s.state.Available
	s.state.Problem = ""
	return s.state
}

/*
InstallUpdate puts the downloaded update in place and restarts into it.

The application quits; Wails' helper swaps the files once it has, and starts
the new version — rolling back to this one if the new one will not start. It
takes whatever was last downloaded, so only what is ready, which is the version
on screen, gets that far.
*/
func (s *Service) InstallUpdate(ctx context.Context) error {
	updater, problem := s.installable()
	if updater == nil {
		return errors.New(problem)
	}
	if !s.UpdateState().Ready {
		return errors.New("the new version is not ready to install; download it first")
	}
	if err := updater.Restart(ctx); err != nil {
		s.mu.Lock()
		s.state.Problem = err.Error()
		s.mu.Unlock()
		return err
	}
	return nil
}

/*
DiscardUpdate declines a downloaded update for now. Wails' updater replaces
what it staged when the next one is downloaded.
*/
func (s *Service) DiscardUpdate() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.Ready = false
}

/*
Start begins checking as the settings ask, until the context ends.

One loop for the life of the application, whatever the settings say now: they
are read each time it wakes, so a change needs no restart.
*/
func (s *Service) Start(ctx context.Context) {
	go func() {
		settled := time.NewTimer(settleTime)
		defer settled.Stop()
		/*
			Woken often, acting rarely.

			The interval is a day or a week, and a timer that long does not
			survive a laptop being closed — so this wakes hourly and asks the
			settings whether a check is actually due.
		*/
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()

		for {
			starting := false
			select {
			case <-ctx.Done():
				return
			case <-settled.C:
				starting = true
			case <-ticker.C:
			case <-s.changed:
			}
			if s.due(time.Now(), starting) {
				// Checking sooner, because the settings were just saved, is the
				// check after starting too.
				settled.Stop()
				if !guard.Run("checking for a new version", func() { s.checkAndMaybeDownload(ctx) }) {
					// Not still checking, and not due again at the next look.
					s.mu.Lock()
					s.state.Checking = false
					s.mu.Unlock()
					s.store.MarkChecked(time.Now())
				}
			}
		}
	}()
}

// due reports whether to check now, by itself.
func (s *Service) due(now time.Time, starting bool) bool {
	settings := s.store.Settings()
	if settings.Every == NeverCheck {
		return false
	}
	s.mu.RLock()
	putOffIsOver := settings.PutOff != "" && !s.state.Offer && asksAgain(s.putOffAt, now)
	s.mu.RUnlock()
	if starting {
		return settings.OnLaunch || putOffIsOver
	}
	return settings.Due(now) || putOffIsOver
}

/*
checkAndMaybeDownload checks, fetches too where that was asked for, and then
offers what it found: once the download is over, so that there is nothing left
to wait for, and also where it failed.
*/
func (s *Service) checkAndMaybeDownload(ctx context.Context) {
	if !s.check(ctx) {
		return
	}
	state, settings := s.UpdateState(), s.store.Settings()
	if settings.Download && settings.Every != NeverCheck && state.SelfUpdate && !state.Ready && settings.Skipped != state.Available {
		s.DownloadUpdate(ctx)
	}
	s.offer(false)
}

/*
DefaultPath returns where update settings belong on this machine: under the
user's own configuration directory, where another account cannot change them.
*/
func DefaultPath() string {
	if config, err := os.UserConfigDir(); err == nil && config != "" {
		return filepath.Join(config, "baraza", "updates.json")
	}
	return ""
}
