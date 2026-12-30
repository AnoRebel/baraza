package updater

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/AnoRebel/baraza/apps/desktop/internal/buildinfo"
	"github.com/AnoRebel/baraza/apps/desktop/internal/whatsnew"
	wails "github.com/wailsapp/wails/v3/pkg/updater"
)

/*
When somebody is told of a new version, and in which words.

The days between are the test's own: inside synctest the clock moves only when
everything is waiting for it. That is also why the feed answers in place of the
network there, since a real connection is never finished waiting.
*/

// feed is where updates come from: one version offered, whatever words are
// beside it, and how often each was asked for.
type feed struct {
	t   *testing.T
	key ed25519.PrivateKey

	mu        sync.Mutex
	version   string
	words     []byte
	down      bool
	spoilt    bool
	slow      time.Duration // how long a download takes
	stopsAt   int           // the byte after which a slow one stops arriving
	checks    int
	downloads int
	// during is what happens while an address is being asked for, by the end
	// of that address.
	during map[string]func(*http.Request) error
}

func (f *feed) offer(version string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.version = version
}

func (f *feed) set(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
}

func (f *feed) counted() (checks, downloads int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.checks, f.downloads
}

func (f *feed) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	version, words, down, spoilt := f.version, f.words, f.down, f.spoilt
	switch r.URL.Path {
	case "/latest/baraza-update-manifest.json":
		f.checks++
	case "/latest/artifact":
		f.downloads++
	}
	f.mu.Unlock()

	payload := []byte("the new version")
	switch {
	case down:
		http.Error(w, "down", http.StatusBadGateway)
	case r.URL.Path == "/latest/baraza-update-manifest.json":
		sum := sha512.Sum512(payload)
		signature, err := f.key.Sign(nil, sum[:], &ed25519.Options{Hash: crypto.SHA512})
		if err != nil {
			f.t.Error(err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"schemaVersion": 1, "version": version, "artifacts": []any{map[string]any{
				"url": "artifact", "platform": runtime.GOOS, "arch": runtime.GOARCH,
				"digestAlgo": "sha512", "digest": base64.StdEncoding.EncodeToString(sum[:]),
				"signatureAlgo": "ed25519ph", "signature": base64.StdEncoding.EncodeToString(signature),
			}},
		})
	case r.URL.Path == "/latest/baraza-whats-new.json" && words != nil:
		_, _ = w.Write(words)
	case r.URL.Path == "/latest/artifact":
		if spoilt {
			payload = []byte("something else")
		}
		_, _ = w.Write(payload)
	default:
		http.NotFound(w, r)
	}
}

// RoundTrip answers without a network.
func (f *feed) RoundTrip(r *http.Request) (*http.Response, error) {
	if happen := f.during[path.Base(r.URL.Path)]; happen != nil {
		if err := happen(r); err != nil {
			return nil, err
		}
	}
	recorder := httptest.NewRecorder()
	f.ServeHTTP(recorder, r)
	response := recorder.Result()
	response.Request = r
	f.mu.Lock()
	defer f.mu.Unlock()
	if path.Base(r.URL.Path) == "artifact" && f.slow > 0 {
		each := f.slow / time.Duration(recorder.Body.Len())
		response.Body = &trickle{Buffer: recorder.Body, ctx: r.Context(), each: each, stopsAt: f.stopsAt}
	}
	return response, nil
}

// trickle gives a byte at a time, and after stopsAt of them no more, with the
// connection still up.
type trickle struct {
	*bytes.Buffer
	ctx     context.Context
	each    time.Duration
	stopsAt int
	read    int
}

func (b *trickle) Read(p []byte) (int, error) {
	if b.Len() == 0 {
		return 0, io.EOF
	}
	if b.stopsAt > 0 && b.read == b.stopsAt {
		return stalled{b.ctx}.Read(p)
	}
	select {
	case <-b.ctx.Done():
		return 0, b.ctx.Err()
	case <-time.After(b.each):
	}
	b.read++
	return b.Buffer.Read(p[:1])
}

func (b *trickle) Close() error { return nil }

// service is an application started with these settings, or a new person's
// where the path is empty.
func (f *feed) service(publicKey []byte, settingsPath string, self bool) *Service {
	f.t.Helper()
	if settingsPath == "" {
		settingsPath = filepath.Join(f.t.TempDir(), "updates.json")
	}
	s := NewService("http://feed.test/latest/baraza-update-manifest.json", publicKey, settingsPath)
	s.client = &http.Client{Transport: notFoundIsError{base: f}}
	s.Eligibility = func() (bool, string) { return self, "not running from an AppImage" }
	if err := s.Use(wails.New(stubHost{})); err != nil {
		f.t.Fatalf("Use: %v", err)
	}
	return s
}

// running starts the schedule, and gives what has been offered since and how
// to quit.
func running(s *Service) (offered func() []string, quit func()) {
	var mu sync.Mutex
	var versions []string
	s.Offered = func(version string) {
		mu.Lock()
		defer mu.Unlock()
		versions = append(versions, version)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.Start(ctx)
	return func() []string {
			mu.Lock()
			defer mu.Unlock()
			return slices.Clone(versions)
		}, func() {
			cancel()
			synctest.Wait()
		}
}

// after lets time pass, and whatever comes due in it finish.
func after(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

func wordsFor(t *testing.T, key ed25519.PrivateKey, versions ...string) []byte {
	t.Helper()
	var all []whatsnew.Version
	for _, v := range versions {
		lines := whatsnew.Lines{New: []string{"What came in " + v + "."}}
		all = append(all, whatsnew.Version{Version: v, Date: "2027-01-15", En: lines, Sw: lines})
	}
	raw, err := json.Marshal(all)
	if err != nil {
		t.Fatal(err)
	}
	file, err := whatsnew.Sign(raw, key)
	if err != nil {
		t.Fatal(err)
	}
	return file
}

func versionsOf(news []whatsnew.Version) []string {
	var versions []string
	for _, v := range news {
		versions = append(versions, v.Version)
	}
	return versions
}

// Over a real connection, and beside the manifest wherever that is.
func TestWhatIsNewSinceOursComesWithANewVersion(t *testing.T) {
	key, public := newKey(t)
	f := &feed{t: t, key: key, version: "2.0.0", words: wordsFor(t, key, "2.1.0", "2.0.0", "1.9.0", buildinfo.Version)}
	server := httptest.NewServer(f)
	t.Cleanup(server.Close)
	s := service(t, server.URL+"/latest/baraza-update-manifest.json?again=1", public, true)

	state := s.CheckForUpdate(context.Background())
	if got := versionsOf(state.News); !slices.Equal(got, []string{"2.0.0", "1.9.0"}) || state.Problem != "" {
		t.Fatalf("the words are for %v, with the problem %q", got, state.Problem)
	}
	if state.News[0].Sw.New[0] != "What came in 2.0.0." {
		t.Errorf("the words are %+v", state.News[0])
	}

	f.offer(buildinfo.Version)
	if state := s.CheckForUpdate(context.Background()); state.News != nil || state.Offer || state.Available != "" {
		t.Errorf("up to date again, and still offering %+v", state)
	}
}

// No words is a window without them, never a problem and never the words of
// some other version.
func TestWordsThatCannotBeShownAreLeftOut(t *testing.T) {
	key, public := newKey(t)
	other, _ := newKey(t)
	good := wordsFor(t, key, "2.0.0")
	for name, words := range map[string][]byte{
		"missing":                 nil,
		"signed with another key": wordsFor(t, other, "2.0.0"),
		"too large":               append(bytes.Clone(good), bytes.Repeat([]byte(" "), whatsnew.MaxSize)...),
		"from before it":          wordsFor(t, key, "1.9.0", "1.8.0"),
	} {
		t.Run(name, func(t *testing.T) {
			f := &feed{t: t, key: key, version: "2.0.0", words: words}
			state := f.service(public, "", true).CheckForUpdate(context.Background())
			if state.News != nil || state.Problem != "" || !state.Offer || state.Available != "2.0.0" {
				t.Errorf("gave %+v", state)
			}
		})
	}
}

// slowWords is a feed whose words never finish coming.
type slowWords struct {
	*feed
	begin bool // whether they at least begin
}

func (f slowWords) RoundTrip(r *http.Request) (*http.Response, error) {
	if !strings.HasSuffix(r.URL.Path, "/baraza-whats-new.json") {
		return f.feed.RoundTrip(r)
	}
	if !f.begin {
		<-r.Context().Done()
		return nil, r.Context().Err()
	}
	return &http.Response{StatusCode: http.StatusOK, Request: r, Body: io.NopCloser(stalled{r.Context()})}, nil
}

type stalled struct{ ctx context.Context }

func (b stalled) Read([]byte) (int, error) {
	<-b.ctx.Done()
	return 0, b.ctx.Err()
}

func TestLateWordsAreNotWaitedFor(t *testing.T) {
	for name, begin := range map[string]bool{"never answered": false, "stuck half way": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				key, public := newKey(t)
				f := &feed{t: t, key: key, version: "2.0.0"}
				s := f.service(public, "", true)
				s.client.Transport = slowWords{f, begin}
				began := time.Now()
				state := s.CheckForUpdate(t.Context())
				if took := time.Since(began); took != 5*time.Second {
					t.Errorf("it took %s", took)
				}
				if state.News != nil || state.Problem != "" || !state.Offer {
					t.Errorf("gave %+v", state)
				}
			})
		})
	}
}

func TestAnAutomaticCheckOffersOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		key, public := newKey(t)
		f := &feed{t: t, key: key, version: "2.0.0", words: wordsFor(t, key, "2.0.0")}
		s := f.service(public, "", true)
		offered, quit := running(s)
		defer quit()

		after(29 * time.Second)
		if s.UpdateState().Offer {
			t.Error("the first seconds were not left alone")
		}
		after(2 * time.Second)
		if state := s.UpdateState(); !state.Offer || len(state.News) != 1 {
			t.Fatalf("shortly after starting: %+v", state)
		}

		// Nobody has answered, and it is found again every day.
		after(5 * 24 * time.Hour)
		if checks, _ := f.counted(); checks < 5 || checks > 6 {
			t.Errorf("checked %d times in five days", checks)
		}
		if got := offered(); !slices.Equal(got, []string{"2.0.0"}) {
			t.Errorf("offered %v", got)
		}

		f.offer("2.1.0")
		after(25 * time.Hour)
		if got := offered(); !slices.Equal(got, []string{"2.0.0", "2.1.0"}) || !s.UpdateState().Offer {
			t.Errorf("with a newer one, offered %v", got)
		}
	})
}

// A check that panics is one check missed: it is made again the next day, and
// nobody is left looking at one that never ends.
func TestACheckThatPanicsIsMadeAgainTheNextDay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		key, public := newKey(t)
		f := &feed{t: t, key: key, version: "2.0.0"}
		var asked atomic.Int32
		f.during = map[string]func(*http.Request) error{"baraza-update-manifest.json": func(*http.Request) error {
			if asked.Add(1) == 1 {
				panic("a feed that cannot be read")
			}
			return nil
		}}
		s := f.service(public, "", true)
		_, quit := running(s)
		defer quit()

		after(20 * time.Hour)
		if state := s.UpdateState(); asked.Load() != 1 || state.Checking {
			t.Errorf("within the day it was asked %d times, and it says %+v", asked.Load(), state)
		}
		after(6 * time.Hour)
		if asked.Load() != 2 || !s.UpdateState().Offer {
			t.Errorf("the next day it was asked %d times, and it says %+v", asked.Load(), s.UpdateState())
		}
	})
}

func TestLaterAsksAgainAfterADay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		key, public := newKey(t)
		f := &feed{t: t, key: key, version: "2.0.0"}
		s := f.service(public, "", true)
		// Once a week, so it is not the daily check that asks.
		if err := s.SetUpdateSettings(Settings{OnLaunch: true, Every: Weekly}); err != nil {
			t.Fatal(err)
		}
		offered, quit := running(s)
		defer quit()

		after(time.Minute)
		for day := 1; day <= 3; day++ {
			if got := offered(); len(got) != day {
				t.Fatalf("on day %d, offered %v", day, got)
			}
			s.LaterUpdate("2.0.0")
			if s.UpdateState().Offer {
				t.Fatal("still offered after being put off")
			}
			after(23 * time.Hour)
			if got := offered(); len(got) != day {
				t.Fatalf("asked again within the day: %v", got)
			}
			after(2 * time.Hour)
		}

		// With no connection when the day is over, as soon as there is one.
		s.LaterUpdate("2.0.0")
		f.set(func() { f.down = true })
		after(40 * time.Hour)
		if s.UpdateState().Offer {
			t.Error("offered with nothing to fetch it from")
		}
		f.set(func() { f.down = false })
		after(time.Hour)
		if !s.UpdateState().Offer {
			t.Error("not asked again once it could be")
		}
	})
}

// The daily check comes round before the day is over, and says nothing.
func TestTheDailyCheckLeavesWhatWasPutOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		key, public := newKey(t)
		f := &feed{t: t, key: key, version: "2.0.0"}
		s := f.service(public, "", true)
		offered, quit := running(s)
		defer quit()
		after(5 * time.Hour)
		s.LaterUpdate("2.0.0")
		after(22 * time.Hour)
		if checks, _ := f.counted(); checks != 2 || len(offered()) != 1 {
			t.Errorf("after 22 hours: %d checks, offered %v", checks, offered())
		}
		after(3 * time.Hour)
		if len(offered()) != 2 {
			t.Error("not asked again once the day was over")
		}
	})
}

func TestLaterAsksAgainAtTheNextStart(t *testing.T) {
	for _, c := range []struct {
		name  string
		every Interval
		want  bool
	}{
		// "Check shortly after starting" is off in both.
		{"checking by itself", Weekly, true},
		{"only when asked", NeverCheck, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				key, public := newKey(t)
				settings := filepath.Join(t.TempDir(), "updates.json")
				f := &feed{t: t, key: key, version: "2.0.0"}
				before := f.service(public, settings, true)
				if err := before.SetUpdateSettings(Settings{Every: c.every}); err != nil {
					t.Fatal(err)
				}
				before.CheckForUpdate(t.Context())
				before.LaterUpdate("2.0.0")

				s := f.service(public, settings, true)
				_, quit := running(s)
				after(31 * time.Second)
				if got := s.UpdateState().Offer; got != c.want {
					t.Errorf("shortly after the next start, offered = %v", got)
				}
				quit()

				// Once updated there is nothing left to ask, and the start after
				// that is quiet again.
				if !c.want {
					return
				}
				f.offer(buildinfo.Version)
				s.CheckForUpdate(t.Context())
				asked, _ := f.counted()
				_, quit = running(f.service(public, settings, true))
				after(31 * time.Second)
				if checks, _ := f.counted(); checks != asked {
					t.Error("it checked shortly after starting, which is switched off")
				}
				quit()
			})
		})
	}
}

func TestASkippedVersionStaysQuietUntilANewerOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		key, public := newKey(t)
		settings := filepath.Join(t.TempDir(), "updates.json")
		f := &feed{t: t, key: key, version: "2.0.0"}
		s := f.service(public, settings, true)
		offered, quit := running(s)
		after(time.Minute)
		s.SkipUpdate("2.0.0")
		if s.UpdateState().Offer {
			t.Error("still offered after being skipped")
		}
		after(10 * 24 * time.Hour)
		if got := offered(); len(got) != 1 {
			t.Errorf("a skipped version came back: %v", got)
		}
		quit()

		s = f.service(public, settings, true)
		offered, quit = running(s)
		defer quit()
		after(10 * 24 * time.Hour)
		if got := offered(); len(got) != 0 {
			t.Errorf("a skipped version came back after a restart: %v", got)
		}

		if state := s.CheckForUpdate(t.Context()); !state.Offer {
			t.Error("asked for by hand, and still not offered")
		}
		s.SkipUpdate("2.0.0")

		f.offer("2.1.0")
		after(25 * time.Hour)
		if got := offered(); !slices.Equal(got, []string{"2.0.0", "2.1.0"}) {
			t.Errorf("by hand and then with a newer version, offered %v", got)
		}
	})
}

// An answer on its way when a newer version is offered is not about that one.
func TestAnAnswerAboutAnotherVersionIsIgnored(t *testing.T) {
	key, public := newKey(t)
	f := &feed{t: t, key: key, version: "2.0.0"}
	s := f.service(public, "", true)
	s.CheckForUpdate(t.Context())
	f.offer("2.1.0")
	s.CheckForUpdate(t.Context())
	s.SkipUpdate("2.0.0")
	s.LaterUpdate("2.0.0")
	s.LaterUpdate("")
	if got := s.UpdateSettings(); !s.UpdateState().Offer || got.Skipped != "" || got.PutOff != "" {
		t.Errorf("answers about 2.0.0 were taken for 2.1.0: %+v", got)
	}
	s.SkipUpdate("2.1.0")
	if got := s.UpdateSettings(); s.UpdateState().Offer || got.Skipped != "2.1.0" {
		t.Errorf("skipping 2.1.0 gave %+v", got)
	}
}

// Choosing not to be told takes back what was told unasked, and only that.
func TestOnlyWhenIAskWithdrawsWhatCameByItself(t *testing.T) {
	key, public := newKey(t)
	for name, c := range map[string]struct {
		byItself, byHand bool
	}{
		"by itself":             {true, false},
		"by hand":               {false, true},
		"by itself, then asked": {true, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := &feed{t: t, key: key, version: "2.0.0"}
			s := f.service(public, "", true)
			if c.byItself {
				s.checkAndMaybeDownload(t.Context())
			}
			if c.byHand {
				s.CheckForUpdate(t.Context())
			}
			if err := s.SetUpdateSettings(Settings{Every: Weekly}); err != nil || !s.UpdateState().Offer {
				t.Fatalf("another choice took the offer back (%v)", err)
			}
			if err := s.SetUpdateSettings(Settings{Every: NeverCheck}); err != nil {
				t.Fatal(err)
			}
			if got := s.UpdateState().Offer; got != c.byHand {
				t.Errorf("still offered = %v", got)
			}
		})
	}
}

func TestOnlyWhenIAskStopsTheDownloadToo(t *testing.T) {
	key, public := newKey(t)
	f := &feed{t: t, key: key, version: "2.0.0"}
	s := f.service(public, "", true)
	if err := s.SetUpdateSettings(Settings{Every: Daily, Download: true}); err != nil {
		t.Fatal(err)
	}
	f.during = map[string]func(*http.Request) error{"baraza-update-manifest.json": func(*http.Request) error {
		return s.SetUpdateSettings(Settings{Every: NeverCheck, Download: true})
	}}
	s.checkAndMaybeDownload(t.Context())
	if _, downloads := f.counted(); downloads != 0 || s.UpdateState().Offer {
		t.Errorf("chosen during a check, and yet %d downloads and %+v", downloads, s.UpdateState())
	}
}

// A feed that never answers does not keep every later check waiting.
func TestAStalledFeedIsGivenUpOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		key, public := newKey(t)
		f := &feed{t: t, key: key, version: "2.0.0"}
		s := f.service(public, "", true)
		f.during = map[string]func(*http.Request) error{"baraza-update-manifest.json": func(r *http.Request) error {
			select {
			case <-r.Context().Done():
				return r.Context().Err()
			case <-time.After(10 * time.Hour):
				return nil
			}
		}}
		began := time.Now()
		state := s.CheckForUpdate(t.Context())
		if took := time.Since(began); took != time.Minute || state.Problem == "" || state.Offer || state.Checking {
			t.Errorf("after %s: %+v", took, state)
		}
		if !s.UpdateSettings().LastChecked.IsZero() {
			t.Error("it counts as a check")
		}
		f.during = nil
		if !s.CheckForUpdate(t.Context()).Offer {
			t.Error("the next check found nothing")
		}
	})
}

/*
A download that ends after a newer version was found is not that version.

Restarting puts in place whatever was last downloaded, so calling it ready
would install 2.0.0 under the name of 2.1.0.
*/
func TestADownloadOvertakenByANewerVersionIsNotReady(t *testing.T) {
	key, public := newKey(t)
	f := &feed{t: t, key: key, version: "2.0.0"}
	s := f.service(public, "", true)
	s.CheckForUpdate(t.Context())
	f.during = map[string]func(*http.Request) error{"artifact": func(*http.Request) error {
		f.offer("2.1.0")
		s.CheckForUpdate(t.Context())
		return nil
	}}
	if state := s.DownloadUpdate(t.Context()); state.Available != "2.1.0" || state.Ready {
		t.Fatalf("2.0.0 passes for 2.1.0: %+v", state)
	}

	f.during = nil
	if state := s.DownloadUpdate(t.Context()); !state.Ready || state.Available != "2.1.0" {
		t.Errorf("2.1.0 itself gave %+v", state)
	}
}

/*
The same the other way: a download begun once the newer one is known to the
updater, and before its words have come.
*/
func TestADownloadBegunAheadOfItsWordsIsNotTheOlderVersion(t *testing.T) {
	key, public := newKey(t)
	f := &feed{t: t, key: key, version: "2.0.0"}
	s := f.service(public, "", true)
	s.CheckForUpdate(t.Context())
	f.offer("2.1.0")
	var state State
	f.during = map[string]func(*http.Request) error{"baraza-whats-new.json": func(*http.Request) error {
		state = s.DownloadUpdate(t.Context())
		return nil
	}}
	s.CheckForUpdate(t.Context())
	if state.Available != "2.0.0" || state.Ready {
		t.Errorf("2.1.0 passes for 2.0.0: %+v", state)
	}
}

/*
Somebody may ask for a download that has already begun by itself. They wait for
that one, and hear how it went.
*/
func TestADownloadAskedForTwiceIsMadeOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		key, public := newKey(t)
		f := &feed{t: t, key: key, version: "2.0.0", slow: time.Minute}
		s := f.service(public, "", true)
		s.CheckForUpdate(t.Context())
		go s.DownloadUpdate(t.Context())
		after(time.Second)
		if state := s.DownloadUpdate(t.Context()); !state.Ready || state.Problem != "" {
			t.Errorf("asking during it gave %+v", state)
		}
		if _, downloads := f.counted(); downloads != 1 {
			t.Errorf("downloaded %d times", downloads)
		}
	})
}

// However long it takes: only a minute with nothing at all is given up on.
func TestASlowDownloadThatStillMovesGoesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		key, public := newKey(t)
		f := &feed{t: t, key: key, version: "2.0.0", slow: 14 * time.Minute}
		s := f.service(public, "", true)
		s.CheckForUpdate(t.Context())
		if state := s.DownloadUpdate(t.Context()); !state.Ready || state.Problem != "" {
			t.Errorf("gave %+v", state)
		}
	})
}

// One that never ended would hold every later download, and the schedule.
func TestADownloadThatStopsArrivingIsGivenUpOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		key, public := newKey(t)
		f := &feed{t: t, key: key, version: "2.0.0", slow: 15 * time.Second, stopsAt: 5}
		s := f.service(public, "", true)
		s.CheckForUpdate(t.Context())
		ended := make(chan State, 1)
		began := time.Now()
		go func() { ended <- s.DownloadUpdate(t.Context()) }()
		select {
		case state := <-ended:
			if took := time.Since(began); took != 65*time.Second || state.Ready || !strings.Contains(state.Problem, "stopped arriving") {
				t.Errorf("after %s: %+v", took, state)
			}
		case <-time.After(24 * time.Hour):
			t.Fatal("a day later it is still waiting")
		}

		f.set(func() { f.stopsAt = 0 })
		if state := s.DownloadUpdate(t.Context()); !state.Ready || state.Problem != "" {
			t.Errorf("trying again gave %+v", state)
		}
	})
}

func TestWaitingForADownloadCanBeGivenUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		key, public := newKey(t)
		f := &feed{t: t, key: key, version: "2.0.0", slow: 10 * time.Minute}
		s := f.service(public, "", true)
		s.CheckForUpdate(t.Context())
		go s.DownloadUpdate(t.Context())
		synctest.Wait()

		waiting, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		began := time.Now()
		state := s.DownloadUpdate(waiting)
		if took := time.Since(began); took != time.Second || state.Ready || state.Problem != "" {
			t.Errorf("after %s: %+v", took, state)
		}
		after(10 * time.Minute)
		if !s.UpdateState().Ready {
			t.Error("the download itself was given up too")
		}
	})
}

// Restarting would otherwise put in place whatever was downloaded last.
func TestOnlyWhatIsReadyIsInstalled(t *testing.T) {
	key, public := newKey(t)
	f := &feed{t: t, key: key, version: "2.0.0"}
	s := f.service(public, "", true)
	s.CheckForUpdate(t.Context())
	if err := s.InstallUpdate(t.Context()); err == nil || !strings.Contains(err.Error(), "download it first") {
		t.Errorf("installing what was not downloaded gave %v", err)
	}
}

// The last answer is the one that holds, and answering what was never asked
// changes nothing.
func TestTheLastAnswerHolds(t *testing.T) {
	key, public := newKey(t)
	settings := filepath.Join(t.TempDir(), "updates.json")
	f := &feed{t: t, key: key, version: "2.0.0"}
	s := f.service(public, settings, true)
	s.CheckForUpdate(t.Context())
	s.LaterUpdate("2.0.0")
	s.SkipUpdate("2.0.0")
	if got := s.UpdateSettings(); got.Skipped != "2.0.0" || got.PutOff != "" {
		t.Errorf("put off and then skipped: %+v", got)
	}

	s = f.service(public, settings, true)
	s.LaterUpdate("2.0.0")
	s.SkipUpdate("2.0.0")
	if got := s.UpdateSettings(); got.Skipped != "2.0.0" || got.PutOff != "" {
		t.Errorf("answered with nothing offered: %+v", got)
	}

	s.CheckForUpdate(t.Context())
	s.LaterUpdate("2.0.0")
	if got := s.UpdateSettings(); got.Skipped != "" || got.PutOff != "2.0.0" {
		t.Errorf("skipped and then put off: %+v", got)
	}
}

// Whatever was put off is put off for automatic checks alone.
func TestACheckByHandOffersWhatWasPutOff(t *testing.T) {
	key, public := newKey(t)
	f := &feed{t: t, key: key, version: "2.0.0"}
	s := f.service(public, "", true)
	s.CheckForUpdate(t.Context())
	s.LaterUpdate("2.0.0")
	if state := s.CheckForUpdate(t.Context()); !state.Offer {
		t.Errorf("gave %+v", state)
	}

	// One that finds out nothing offers nothing.
	s.LaterUpdate("2.0.0")
	f.set(func() { f.down = true })
	if state := s.CheckForUpdate(t.Context()); state.Offer || state.Problem == "" {
		t.Errorf("a failed check gave %+v", state)
	}
}

func TestOnlyWhenIAskNeverChecksByItself(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		key, public := newKey(t)
		f := &feed{t: t, key: key, version: "2.0.0"}
		s := f.service(public, "", true)
		if err := s.SetUpdateSettings(Settings{OnLaunch: true, Every: NeverCheck}); err != nil {
			t.Fatal(err)
		}
		offered, quit := running(s)
		defer quit()

		after(30 * 24 * time.Hour)
		if checks, _ := f.counted(); checks != 0 || len(offered()) != 0 {
			t.Fatalf("checked %d times and offered %v", checks, offered())
		}
		if !s.CheckForUpdate(t.Context()).Offer {
			t.Error("asked for by hand, and not offered")
		}
		s.LaterUpdate("2.0.0")
		after(30 * 24 * time.Hour)
		if checks, _ := f.counted(); checks != 1 || len(offered()) != 1 {
			t.Errorf("what was put off came by itself: %d checks, offered %v", checks, offered())
		}

		// Changed without a restart, it is due now rather than within the hour.
		if err := s.SetUpdateSettings(Settings{Every: Daily}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if len(offered()) != 2 {
			t.Error("checking every day began only later")
		}
		if err := s.SetUpdateSettings(Settings{OnLaunch: true, Every: NeverCheck}); err != nil {
			t.Fatal(err)
		}
		s.LaterUpdate("2.0.0")
		asked, _ := f.counted()
		after(30 * 24 * time.Hour)
		if checks, _ := f.counted(); checks != asked {
			t.Error("it went on checking after being told not to")
		}
	})
}

func TestTheOfferWaitsForTheDownload(t *testing.T) {
	start := func(t *testing.T, change func(*feed)) (*feed, *Service, func() []string, func()) {
		key, public := newKey(t)
		f := &feed{t: t, key: key, version: "2.0.0", slow: 10 * time.Minute}
		change(f)
		s := f.service(public, "", true)
		if err := s.SetUpdateSettings(Settings{OnLaunch: true, Every: Daily, Download: true}); err != nil {
			t.Fatal(err)
		}
		offered, quit := running(s)
		after(time.Minute)
		if _, downloads := f.counted(); downloads != 1 || s.UpdateState().Offer {
			t.Fatalf("a minute in: %d downloads, %+v", downloads, s.UpdateState())
		}
		return f, s, offered, quit
	}

	t.Run("which works", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f, s, offered, quit := start(t, func(*feed) {})
			defer quit()
			after(10 * time.Minute)
			if state := s.UpdateState(); !state.Offer || !state.Ready || len(offered()) != 1 {
				t.Errorf("once downloaded: %+v", state)
			}
			after(3 * 24 * time.Hour)
			if _, downloads := f.counted(); downloads != 1 {
				t.Errorf("the same version was downloaded %d times", downloads)
			}
		})
	})
	t.Run("which fails", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			_, s, offered, quit := start(t, func(f *feed) { f.spoilt = true })
			defer quit()
			after(10 * time.Minute)
			if state := s.UpdateState(); !state.Offer || state.Ready || len(offered()) != 1 {
				t.Errorf("once it failed: %+v", state)
			}
		})
	})
	t.Run("and may be answered before it ends", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f, s, offered, quit := start(t, func(*feed) {})
			defer quit()
			s.CheckForUpdate(t.Context())
			s.SkipUpdate("2.0.0")
			after(3 * 24 * time.Hour)
			if s.UpdateState().Offer || len(offered()) != 1 {
				t.Errorf("skipped while it was downloading, and offered %v", offered())
			}
			// A skipped version is not worth fetching either.
			s.DiscardUpdate()
			after(3 * 24 * time.Hour)
			if _, downloads := f.counted(); downloads != 1 {
				t.Errorf("a skipped version was downloaded %d times", downloads)
			}
		})
	})
	t.Run("and an answer is for the version that was seen", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f, s, offered, quit := start(t, func(*feed) {})
			defer quit()
			after(10 * time.Minute)
			f.offer("2.1.0")
			after(24*time.Hour - 5*time.Minute)
			if state := s.UpdateState(); state.Available != "2.1.0" || state.Offer {
				t.Fatalf("while the newer one downloads: %+v", state)
			}
			s.SkipUpdate("2.0.0")
			after(time.Hour)
			if got := offered(); !slices.Equal(got, []string{"2.0.0", "2.1.0"}) {
				t.Errorf("skipping 2.0.0 lost the one after it: %v", got)
			}
		})
	})
	t.Run("unless this copy cannot use one", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			key, public := newKey(t)
			f := &feed{t: t, key: key, version: "2.0.0"}
			s := f.service(public, "", false)
			if err := s.SetUpdateSettings(Settings{OnLaunch: true, Every: Daily, Download: true}); err != nil {
				t.Fatal(err)
			}
			_, quit := running(s)
			defer quit()
			after(time.Minute)
			if state := s.UpdateState(); !state.Offer || state.Problem != "" {
				t.Errorf("gave %+v", state)
			}
		})
	})
}

// A clock put back neither silences what was put off nor asks without end.
func TestPuttingOffByAClockThatMoves(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		name     string
		putOffAt time.Time
		want     bool
	}{
		{"just now", now, false},
		{"yesterday, nearly", now.Add(-23 * time.Hour), false},
		{"a day ago", now.Add(-24 * time.Hour), true},
		{"a week ago, with the laptop closed", now.Add(-7 * 24 * time.Hour), true},
		{"in the future", now.Add(time.Minute), true},
		{"before this start", time.Time{}, true},
	} {
		if got := asksAgain(c.putOffAt, now); got != c.want {
			t.Errorf("put off %s: asks again = %v", c.name, got)
		}
	}

	// By the clock on the wall, which goes on while a laptop sleeps.
	key, public := newKey(t)
	f := &feed{t: t, key: key, version: "2.0.0"}
	s := f.service(public, "", true)
	s.CheckForUpdate(t.Context())
	s.LaterUpdate("2.0.0")
	if s.putOffAt != s.putOffAt.Round(0) || s.putOffAt.IsZero() {
		t.Errorf("put off at %v", s.putOffAt)
	}
}

// By hand and by itself at once: one offer, and it is there.
func TestChecksAtTheSameTimeOfferOnce(t *testing.T) {
	key, public := newKey(t)
	f := &feed{t: t, key: key, version: "2.0.0", words: wordsFor(t, key, "2.0.0")}
	s := f.service(public, "", true)
	var mu sync.Mutex
	offered := 0
	s.Offered = func(string) {
		mu.Lock()
		defer mu.Unlock()
		offered++
	}
	var all sync.WaitGroup
	for i := range 20 {
		all.Go(func() {
			if i%2 == 0 {
				s.CheckForUpdate(t.Context())
			} else {
				s.checkAndMaybeDownload(t.Context())
			}
			_ = s.SetUpdateSettings(Defaults())
		})
	}
	all.Wait()
	if state := s.UpdateState(); offered != 1 || !state.Offer || state.Checking || len(state.News) != 1 {
		t.Errorf("offered %d times, and is %+v", offered, state)
	}
}
