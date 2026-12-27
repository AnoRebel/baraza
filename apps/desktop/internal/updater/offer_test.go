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
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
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
	slow      time.Duration
	checks    int
	downloads int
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
	version, words, down, spoilt, slow := f.version, f.words, f.down, f.spoilt, f.slow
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
		time.Sleep(slow)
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
	recorder := httptest.NewRecorder()
	f.ServeHTTP(recorder, r)
	response := recorder.Result()
	response.Request = r
	return response, nil
}

// service is an application started with these settings, or a new person's
// where the path is empty.
func (f *feed) service(publicKey []byte, settingsPath string, self bool) *Service {
	f.t.Helper()
	if settingsPath == "" {
		settingsPath = filepath.Join(f.t.TempDir(), "updates.json")
	}
	s := NewService("http://feed.test/latest/baraza-update-manifest.json", publicKey, settingsPath)
	s.client = &http.Client{Transport: notFoundIsError{f}}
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
			s.LaterUpdate()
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
		s.LaterUpdate()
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
		s.LaterUpdate()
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
				path := filepath.Join(t.TempDir(), "updates.json")
				f := &feed{t: t, key: key, version: "2.0.0"}
				before := f.service(public, path, true)
				if err := before.SetUpdateSettings(Settings{Every: c.every}); err != nil {
					t.Fatal(err)
				}
				before.CheckForUpdate(t.Context())
				before.LaterUpdate()

				s := f.service(public, path, true)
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
				_, quit = running(f.service(public, path, true))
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
		path := filepath.Join(t.TempDir(), "updates.json")
		f := &feed{t: t, key: key, version: "2.0.0"}
		s := f.service(public, path, true)
		offered, quit := running(s)
		after(time.Minute)
		s.SkipUpdate()
		if s.UpdateState().Offer {
			t.Error("still offered after being skipped")
		}
		after(10 * 24 * time.Hour)
		if got := offered(); len(got) != 1 {
			t.Errorf("a skipped version came back: %v", got)
		}
		quit()

		s = f.service(public, path, true)
		offered, quit = running(s)
		defer quit()
		after(10 * 24 * time.Hour)
		if got := offered(); len(got) != 0 {
			t.Errorf("a skipped version came back after a restart: %v", got)
		}

		if state := s.CheckForUpdate(t.Context()); !state.Offer {
			t.Error("asked for by hand, and still not offered")
		}
		s.SkipUpdate()

		f.offer("2.1.0")
		after(25 * time.Hour)
		if got := offered(); !slices.Equal(got, []string{"2.0.0", "2.1.0"}) {
			t.Errorf("by hand and then with a newer version, offered %v", got)
		}
	})
}

// The last answer is the one that holds, and answering what was never asked
// changes nothing.
func TestTheLastAnswerHolds(t *testing.T) {
	key, public := newKey(t)
	path := filepath.Join(t.TempDir(), "updates.json")
	f := &feed{t: t, key: key, version: "2.0.0"}
	s := f.service(public, path, true)
	s.CheckForUpdate(t.Context())
	s.LaterUpdate()
	s.SkipUpdate()
	if got := s.UpdateSettings(); got.Skipped != "2.0.0" || got.PutOff != "" {
		t.Errorf("put off and then skipped: %+v", got)
	}

	s = f.service(public, path, true)
	s.LaterUpdate()
	s.SkipUpdate()
	if got := s.UpdateSettings(); got.Skipped != "2.0.0" || got.PutOff != "" {
		t.Errorf("answered with nothing offered: %+v", got)
	}

	s.CheckForUpdate(t.Context())
	s.LaterUpdate()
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
	s.LaterUpdate()
	if state := s.CheckForUpdate(t.Context()); !state.Offer {
		t.Errorf("gave %+v", state)
	}

	// One that finds out nothing offers nothing.
	s.LaterUpdate()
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
		s.LaterUpdate()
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
		s.LaterUpdate()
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
			s.SkipUpdate()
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
			s.SkipUpdate()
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
	s.LaterUpdate()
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
