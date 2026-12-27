package attachments

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"uuid"
)

/*
The picture somebody puts behind their own chats.

Checked and written again as a profile picture is, for the same reasons, and
larger: it fills a window. Only its owner is ever given it.
*/

const (
	// MaxBackgroundBytes is the largest picture accepted, as sent.
	MaxBackgroundBytes = 8 << 20

	// backgroundMaxDimension is the longest edge of the picture kept, which
	// fills a large window on a dense display.
	backgroundMaxDimension = 2560
)

/*
DrawBackground checks a picture and draws it again, storing nothing yet: what it
will take up is known only now, and whether there is room is the caller's to
decide.

One that moves is refused rather than stilled, since what would be kept is not
what somebody chose.
*/
func (s *Service) DrawBackground(ctx context.Context, body io.Reader) (*Thumbnail, error) {
	data, err := io.ReadAll(io.LimitReader(body, MaxBackgroundBytes+1))
	if err != nil {
		return nil, fmt.Errorf("attachments: reading the picture: %w", err)
	}
	if len(data) > MaxBackgroundBytes {
		return nil, ErrAvatarTooLarge
	}
	if err := s.LimitsNow(ctx).CheckSize(int64(len(data))); err != nil {
		return nil, err
	}

	// What the bytes are, not what the request said they were.
	contentType := http.DetectContentType(data)
	if !CanThumbnail(contentType) || contentType == "image/gif" || IsAnimated(bytes.NewReader(data), contentType) {
		return nil, ErrNotAnImage
	}
	drawn, err := GenerateThumbnail(bytes.NewReader(data), contentType, backgroundMaxDimension)
	if errors.Is(err, ErrSourceTooLarge) {
		return nil, err
	}
	if err != nil {
		return nil, ErrNotAnImage
	}
	return drawn, nil
}

// PutBackground stores what DrawBackground drew, at a key that is new each
// time, and returns the key. The old file goes when the new key is recorded.
func (s *Service) PutBackground(ctx context.Context, userID uuid.UUID, drawn *Thumbnail) (string, error) {
	return s.putPicture(ctx, "backgrounds/", userID, drawn)
}
