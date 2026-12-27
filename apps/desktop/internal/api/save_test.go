package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

/*
A file takes as long as it takes to download.

What a request is given to finish says nothing about how large a file is or how
slow the connection it comes over.
*/
func TestADownloadTakesAsLongAsItNeeds(t *testing.T) {
	service, server := signedInTo(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("first half, "))
		w.(http.Flusher).Flush()
		time.Sleep(400 * time.Millisecond)
		_, _ = w.Write([]byte("second half"))
	})
	service.clients[server.URL].Timeout = 100 * time.Millisecond

	folder := t.TempDir()
	UseSaveChooser(service, func(name string) (string, error) { return filepath.Join(folder, name), nil })

	saved, err := service.SaveMedia(t.Context(), "/api/attachments/"+fileID, "recording.mp4")
	if err != nil {
		t.Fatalf("the download was cut off: %v", err)
	}
	if contents, _ := os.ReadFile(saved); string(contents) != "first half, second half" {
		t.Errorf("what was saved is %q", contents)
	}
}

/*
One that is stopped ends at once, and leaves nothing behind.

By whoever asked for it, or by the application closing.
*/
func TestADownloadThatIsStoppedLeavesNothing(t *testing.T) {
	for name, stop := range map[string]func(*Service, context.CancelFunc){
		"by the person":      func(_ *Service, cancel context.CancelFunc) { cancel() },
		"by closing the app": func(service *Service, _ context.CancelFunc) { _ = service.ServiceShutdown() },
	} {
		t.Run(name, func(t *testing.T) {
			started := make(chan struct{})
			service, _ := signedInTo(t, func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte("the beginning"))
				w.(http.Flusher).Flush()
				close(started)
				<-r.Context().Done()
			})
			folder := t.TempDir()
			UseSaveChooser(service, func(name string) (string, error) { return filepath.Join(folder, name), nil })

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			ended := make(chan error, 1)
			go func() {
				_, err := service.SaveMedia(ctx, "/api/attachments/"+fileID, "recording.mp4")
				ended <- err
			}()
			<-started
			// Until some of it is on disk, there is nothing to leave behind.
			for left, _ := os.ReadDir(folder); len(left) == 0; left, _ = os.ReadDir(folder) {
				time.Sleep(5 * time.Millisecond)
			}

			stop(service, cancel)
			// Closing the application waits for this; nothing else will.
			if name == "by closing the app" {
				if left, _ := os.ReadDir(folder); len(left) != 0 {
					t.Errorf("%d files were left behind", len(left))
				}
			}
			select {
			case err := <-ended:
				if err == nil {
					t.Error("half a file was called saved")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("it went on")
			}
			if left, _ := os.ReadDir(folder); len(left) != 0 {
				t.Errorf("%d files were left behind", len(left))
			}
		})
	}
}

/*
A server that stays connected and sends nothing more is given up on, however
much it sent before, and so is one that never sent any. Nothing is left behind.
*/
func TestADownloadThatStallsIsGivenUp(t *testing.T) {
	before := stallAfter
	t.Cleanup(func() { stallAfter = before })
	stallAfter = 300 * time.Millisecond

	for name, pieces := range map[string]int{"from the start": 0, "after a while": 5} {
		t.Run(name, func(t *testing.T) {
			service, _ := signedInTo(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				w.(http.Flusher).Flush()
				// Longer in all than the wait, which is for each piece.
				for range pieces {
					time.Sleep(100 * time.Millisecond)
					_, _ = w.Write([]byte("a piece, "))
					w.(http.Flusher).Flush()
				}
				<-r.Context().Done()
			})
			folder := t.TempDir()
			UseSaveChooser(service, func(name string) (string, error) { return filepath.Join(folder, name), nil })

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			began := time.Now()
			_, err := service.SaveMedia(ctx, "/api/attachments/"+fileID, "recording.mp4")
			if ctx.Err() != nil {
				t.Fatal("it was still waiting after five seconds")
			}
			if !errors.Is(err, errStalled) {
				t.Errorf("it ended with %v", err)
			}
			if sending := time.Duration(pieces) * 100 * time.Millisecond; time.Since(began) < sending {
				t.Error("it was given up while pieces were still coming")
			}
			if left, _ := os.ReadDir(folder); len(left) != 0 {
				t.Errorf("%d files were left behind", len(left))
			}
		})
	}
}
