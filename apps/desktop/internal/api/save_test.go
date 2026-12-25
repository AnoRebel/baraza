package api

import (
	"context"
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
