package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

/*
Saving a file to disk, however large.

FetchMedia hands the bytes to the webview, which is right for a picture to show
and wrong for a file to keep: a 2 GB recording would be held in memory twice
over, and anything past mediaLimit was refused outright. Saving streams from
the server straight into the file somebody chose, so its size costs nothing but
disk.
*/

// SaveChooser asks where to save a file, returning "" when somebody cancels.
type SaveChooser func(suggested string) (string, error)

// ErrNoChooser reports that nothing was wired to ask where to save.
var ErrNoChooser = errors.New("this client cannot ask where to save a file")

// stallAfter is how long a server may send nothing in the middle of a download
// before it is given up. A slow one that keeps sending is never cut off.
var stallAfter = 3 * time.Minute

// errStalled reports that a server stopped sending before the file was whole.
var errStalled = errors.New("the server stopped sending the file")

// attentive reads a download, stopping it once a read has waited too long.
type attentive struct {
	io.Reader
	giveUp *time.Timer
}

func (a attentive) Read(p []byte) (int, error) {
	a.giveUp.Reset(stallAfter)
	defer a.giveUp.Stop()
	return a.Reader.Read(p)
}

/*
UseSaveChooser wires how this client asks where to save. A function rather
than a method for the reason UseOpener is: it must not be offered to the
webview.
*/
func UseSaveChooser(service *Service, chooser SaveChooser) {
	service.mu.Lock()
	defer service.mu.Unlock()
	service.chooser = chooser
}

/*
SaveMedia asks where to save a server file and streams it there.

Returns where it was saved, or "" when somebody cancelled. Written to a
temporary file beside the destination and renamed into place at the end, so a
download that fails part way leaves nothing that looks like the finished file.

It takes as long as it needs, and ends when whoever asked for it stops it, the
application closes, or the server has sent nothing for stallAfter.
*/
func (s *Service) SaveMedia(ctx context.Context, path, filename string) (string, error) {
	s.mu.RLock()
	base, client, chooser := s.current, s.clients[s.current], s.chooser
	s.mu.RUnlock()

	if base == "" || client == nil {
		return "", ErrNoServer
	}
	if chooser == nil {
		return "", ErrNoChooser
	}

	destination, err := chooser(filepath.Base(filename))
	if err != nil || destination == "" {
		// A cancelled dialog is somebody changing their mind, not a failure.
		return "", nil
	}

	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	s.mu.Lock()
	if s.closing.Err() != nil {
		s.mu.Unlock()
		return "", s.closing.Err()
	}
	s.downloads.Add(1)
	s.mu.Unlock()
	defer s.downloads.Done()
	defer context.AfterFunc(s.closing, func() { stop(nil) })()

	url := base + "/" + strings.TrimPrefix(path, "/")
	outgoing, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", fmt.Errorf("building the request: %w", err)
	}
	media := &http.Client{
		Transport: mediaTransport, Jar: fileJar{client.Jar, outgoing.URL}, CheckRedirect: mayFollow,
	}
	incoming, err := media.Do(outgoing)
	if err != nil {
		return "", fmt.Errorf("reaching %s: %w", base, err)
	}
	defer incoming.Body.Close()
	if incoming.StatusCode < 200 || incoming.StatusCode >= 300 {
		return "", fmt.Errorf("the server answered %d", incoming.StatusCode)
	}

	partial, err := os.CreateTemp(filepath.Dir(destination), ".baraza-download-*")
	if err != nil {
		return "", fmt.Errorf("creating the file: %w", err)
	}
	giveUp := time.AfterFunc(stallAfter, func() { stop(errStalled) })
	defer giveUp.Stop()
	_, copyErr := io.Copy(partial, attentive{incoming.Body, giveUp})
	if copyErr != nil && ctx.Err() != nil {
		copyErr = context.Cause(ctx)
	}
	closeErr := partial.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(partial.Name())
		return "", fmt.Errorf("saving the file: %w", errors.Join(copyErr, closeErr))
	}
	if err := os.Rename(partial.Name(), destination); err != nil {
		_ = os.Remove(partial.Name())
		return "", fmt.Errorf("saving the file: %w", err)
	}
	return destination, nil
}

/*
ServiceShutdown ends the downloads still going as the application closes, and
gives them a moment to remove what they had so far. Called by Wails, which
does not offer it to the webview.
*/
func (s *Service) ServiceShutdown() error {
	s.mu.Lock()
	s.endDownloads()
	s.mu.Unlock()

	ended := make(chan struct{})
	go func() {
		s.downloads.Wait()
		close(ended)
	}()
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
	}
	return nil
}
