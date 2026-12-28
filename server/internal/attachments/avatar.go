package attachments

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"uuid"
)

/*
Pictures people choose for themselves.

The interface crops and scales the picture before it is sent, but nothing a
client sends is trusted to be what it says: the bytes are sniffed for their
type, decoded under the same limits as a preview, and written again by the
server. Writing them again is also what removes whatever the original carried
besides pixels — a phone photograph's location, the camera, the time it was
taken — which somebody choosing a picture of their face did not mean to
publish.
*/

// MaxAvatarBytes is the largest picture accepted, as sent.
const MaxAvatarBytes = 2 << 20

// picturesDrawnAtOnce bounds how many chosen pictures are decoded together,
// profile pictures and chat backgrounds alike. A few megabytes sent can be
// hundreds once decoded.
const picturesDrawnAtOnce = 2

var (
	// ErrAvatarTooLarge is a picture over MaxAvatarBytes.
	ErrAvatarTooLarge = errors.New("attachments: the picture is larger than allowed")
	// ErrNotAnImage is a picture that is not a PNG, JPEG, GIF or WebP image.
	ErrNotAnImage = errors.New("attachments: the picture is not an image this server reads")
)

// Avatar is a stored picture: where it is, and what it is.
type Avatar struct {
	Key         string
	ContentType string
}

/*
PutAvatar checks, rewrites and stores a picture for a person.

The key is new each time, under the person's own prefix, so the address the
picture is served at can be cached for good: a new picture is a new address.
The old file is the caller's to forget, which recording the new key does.
*/
func (s *Service) PutAvatar(ctx context.Context, userID uuid.UUID, body io.Reader) (*Avatar, error) {
	data, err := io.ReadAll(io.LimitReader(body, MaxAvatarBytes+1))
	if err != nil {
		return nil, fmt.Errorf("attachments: reading the picture: %w", err)
	}
	if len(data) > MaxAvatarBytes {
		return nil, ErrAvatarTooLarge
	}

	// What the bytes are, not what the request said they were.
	contentType := http.DetectContentType(data)
	if !CanThumbnail(contentType) {
		return nil, ErrNotAnImage
	}

	rewritten, err := s.drawPicture(ctx, data, contentType, ThumbnailMaxDimension)
	if errors.Is(err, ErrSourceTooLarge) {
		return nil, ErrAvatarTooLarge
	}
	if err != nil {
		return nil, err
	}

	key, err := s.putPicture(ctx, "avatars/", userID, rewritten)
	if err != nil {
		return nil, err
	}
	return &Avatar{Key: key, ContentType: rewritten.ContentType}, nil
}

// drawPicture draws a chosen picture again once there is a place to, unless
// whoever sent it gives up first.
func (s *Service) drawPicture(ctx context.Context, data []byte, contentType string, maxDimension int) (*Thumbnail, error) {
	select {
	case s.drawing <- struct{}{}:
	case <-ctx.Done():
		return nil, fmt.Errorf("attachments: waiting to draw the picture: %w", ctx.Err())
	}
	defer func() { <-s.drawing }()

	drawn, err := GenerateThumbnail(bytes.NewReader(data), contentType, maxDimension)
	if err != nil && !errors.Is(err, ErrSourceTooLarge) {
		return nil, ErrNotAnImage
	}
	return drawn, err
}

// putPicture stores a picture somebody chose, at a key nobody can guess.
func (s *Service) putPicture(ctx context.Context, prefix string, userID uuid.UUID, picture *Thumbnail) (string, error) {
	token := make([]byte, 12)
	if _, err := rand.Read(token); err != nil {
		return "", fmt.Errorf("attachments: naming the picture: %w", err)
	}
	key := prefix + userID.String() + "/" + hex.EncodeToString(token)

	if err := s.store.Put(ctx, key, bytes.NewReader(picture.Data), int64(len(picture.Data)), picture.ContentType); err != nil {
		// The bytes may have landed all the same.
		s.DiscardPicture(ctx, key)
		return "", fmt.Errorf("attachments: storing the picture: %w", err)
	}
	return key, nil
}

// DiscardPicture removes a stored picture that was not recorded as anybody's,
// now or, where the store cannot, later.
func (s *Service) DiscardPicture(ctx context.Context, key string) {
	s.discardStored(ctx, key, "")
}

// OpenPicture reads a picture somebody chose. The caller closes it.
func (s *Service) OpenPicture(ctx context.Context, key string) (io.ReadCloser, error) {
	body, _, err := s.store.Get(ctx, key)
	return body, err
}
