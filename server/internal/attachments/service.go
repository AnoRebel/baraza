package attachments

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/AnoRebel/baraza/server/internal/db"
	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/storage"
)

// ErrNotFound is returned when no attachment has the given identifier.
var ErrNotFound = errors.New("attachments: not found")

// ErrHeld is returned when deleting a file an event or a scheduled message needs.
var ErrHeld = errors.New("attachments: something else needs that file")

// Attachment is a stored file and what is known about it.
type Attachment struct {
	ID         uuid.UUID
	StorageKey string
	// UploaderID is the uploader's account here, or zero for a file another
	// server's member sent.
	UploaderID      uuid.UUID
	UploaderAddress string
	RoomID          uuid.UUID
	// EventID is empty until the message carrying this file is sent.
	EventID string
	// Filename is what the uploader called it, used only to name a download.
	Filename string
	// OriginServer is the server whose member sent this, empty for a file
	// uploaded here.
	OriginServer string
	// Fetched says the bytes of a file from elsewhere have been copied here.
	Fetched bool
	// ContentType was detected from the content, never declared by the client.
	ContentType string
	Size        int64
	CreatedAt   time.Time

	// Animated says the image moves, so a client shows the file itself rather
	// than a still preview of its first frame.
	Animated bool

	// Caption is what the sender wrote about this file.
	//
	// Per attachment rather than per message: sending four photographs with a
	// line about each is the ordinary case, and one message body cannot say
	// which line describes which picture.
	Caption string

	// Width and Height are the original's dimensions where they are known, so
	// a client can reserve the right space before the image arrives rather
	// than letting the conversation jump as attachments load.
	Width  int
	Height int

	// PreviewKey is empty when no preview was generated, which is the common
	// case: most attachments are not images.
	PreviewKey    string
	PreviewType   string
	PreviewWidth  int
	PreviewHeight int

	/*
		SensitiveSource says who decided this is sensitive, and is empty when
		nobody has.

		Recorded rather than a bare boolean because who marked it decides who
		may unmark it: an uploader may change their mind about their own file,
		but a moderator's decision is not theirs to undo. A boolean would make
		marking advisory, and the people most likely to post something
		unwelcome would be exactly the people able to unmark it.
	*/
	SensitiveSource SensitiveSource
	// SensitiveBy is who marked it, as an address. Shown to moderators so a
	// disputed mark can be traced; never shown to other viewers.
	SensitiveBy string
}

// Sensitive reports whether this media should be obscured until a viewer
// chooses to reveal it.
func (a *Attachment) Sensitive() bool { return a.SensitiveSource != "" }

// HasPreview reports whether a reduced version of this attachment exists.
func (a *Attachment) HasPreview() bool { return a.PreviewKey != "" }

// Service accepts and serves attachments.
type Service struct {
	pool    *db.Pool
	queries *dbgen.Queries
	store   storage.Store
	limits  Limits
	// limitsNow, when set, supplies the limits per request, so an operator's
	// change applies to the next upload without a restart.
	limitsNow func(context.Context) Limits
	// spoolDir is where an upload is held while it is being measured. Empty
	// uses the operating system's temporary directory.
	spoolDir string

	// processor makes previews. Defaults to doing the work in this process,
	// which is safe because decoding is pure Go; an operator who wants the
	// isolation can point it at a sidecar instead.
	processor Processor

	// drawing holds a place for each chosen picture being drawn again.
	drawing chan struct{}

	// scanner is nil when the operator has configured none, which is the
	// default and an ordinary way to run.
	scanner Scanner
	// scannerFailOpen accepts a file the scanner could not decide on. Off by
	// default: a scanner that is down must not become a silent bypass.
	scannerFailOpen bool

	log *slog.Logger
}

// NewService wires the parts an attachment needs.
func NewService(pool *db.Pool, store storage.Store, limits Limits, log *slog.Logger) *Service {
	return &Service{
		pool:      pool,
		queries:   dbgen.New(pool),
		store:     store,
		limits:    limits,
		log:       log,
		processor: LocalProcessor{},
		drawing:   make(chan struct{}, picturesDrawnAtOnce),
	}
}

// WithProcessor sends preview generation elsewhere.
//
// Separate from the constructor for the same reason as the scanner: doing the
// work in this process is the default, and threading a processor through every
// call site would suggest otherwise.
func (s *Service) WithProcessor(processor Processor) *Service {
	s.processor = processor
	return s
}

// WithScanner attaches a malware scanner and its failure policy.
//
// Separate from the constructor because scanning is optional: a server with
// none configured is the default, and threading a nil through every call site
// would suggest otherwise.
func (s *Service) WithScanner(scanner Scanner, failOpen bool) *Service {
	s.scanner = scanner
	s.scannerFailOpen = failOpen
	return s
}

// Limits returns the operator's configured restrictions, so a client can show
// them before someone picks a file rather than after.
func (s *Service) Limits() Limits { return s.limits }

// WithLimits reads the limits from somewhere that can change while the server
// runs, such as the operator's settings.
func (s *Service) WithLimits(now func(context.Context) Limits) *Service {
	s.limitsNow = now
	return s
}

// LimitsNow returns the limits that apply to a request being made now.
func (s *Service) LimitsNow(ctx context.Context) Limits {
	if s.limitsNow != nil {
		return s.limitsNow(ctx)
	}
	return s.limits
}

// Upload stores a file and records it against a room.
//
// The reader is not trusted to be honest about its length, so the file is
// spooled and measured rather than believed. declaredName is used only to name
// a download; anything it implies about the file's type is ignored in favour of
// what the content says.
func (s *Service) Upload(
	ctx context.Context,
	roomID uuid.UUID,
	uploaderID uuid.UUID,
	uploaderAddress string,
	declaredName string,
	body io.Reader,
) (*Attachment, error) {
	// One byte beyond the limit is enough to know the limit was exceeded, and
	// stops a client streaming an unbounded body into the spool.
	limit := s.LimitsNow(ctx).MaxFileSize
	if limit <= 0 {
		limit = DefaultLimits().MaxFileSize
	}

	spooled, size, err := s.spool(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, err
	}
	defer func() {
		spooled.Close()
		os.Remove(spooled.Name())
	}()

	return s.ingest(ctx, roomID, uploaderID, uploaderAddress, declaredName, spooled, size)
}

/*
ingest checks, stores and records a file already spooled to disk.

The one path every file takes, whether it arrived in one request or in pieces:
whatever is checked about a file is checked here, so a way of uploading cannot
be the way around a check.
*/
func (s *Service) ingest(
	ctx context.Context,
	roomID uuid.UUID,
	uploaderID uuid.UUID,
	uploaderAddress string,
	declaredName string,
	spooled *os.File,
	size int64,
) (*Attachment, error) {
	limits := s.LimitsNow(ctx)
	if err := limits.CheckSize(size); err != nil {
		return nil, err
	}

	// The type is decided from the file's opening bytes, whatever the client
	// called it.
	head := make([]byte, detectionWindow)
	read, err := io.ReadFull(spooled, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, fmt.Errorf("attachments: reading the uploaded file: %w", err)
	}
	contentType := DetectType(head[:read])

	if err := limits.CheckType(contentType); err != nil {
		return nil, err
	}

	// Scanned before it is stored, so a rejected file never reaches the object
	// store at all — cleaning one up afterwards would leave a window where it
	// was present.
	if err := s.scan(ctx, spooled, size); err != nil {
		return nil, err
	}

	// Content-addressed, so the same file uploaded twice occupies one place and
	// an identifier cannot be guessed from another.
	key, err := storageKey(spooled)
	if err != nil {
		return nil, err
	}

	if _, err := spooled.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("attachments: rewinding the uploaded file: %w", err)
	}
	if err := s.store.Put(ctx, key, spooled, size, contentType); err != nil {
		return nil, fmt.Errorf("attachments: storing the uploaded file: %w", err)
	}

	// A preview is a convenience, so a failure to make one must not fail the
	// upload: the file is still perfectly usable without it, and a malformed
	// image is exactly the case where generation is expected to fail.
	// Decided from the file's own structure, once, rather than on every read.
	animated := false
	if _, err := spooled.Seek(0, io.SeekStart); err == nil {
		animated = IsAnimated(spooled, contentType)
	}

	preview := s.makePreview(ctx, spooled, contentType, animated)

	var record dbgen.Attachment
	err = s.recordStored(ctx, spooled, key, size, contentType, preview, func(queries *dbgen.Queries) (err error) {
		record, err = queries.CreateAttachment(ctx, dbgen.CreateAttachmentParams{
			ID:              uuid.New(),
			StorageKey:      key,
			UploaderID:      &uploaderID,
			UploaderAddress: uploaderAddress,
			RoomID:          roomID,
			Filename:        safeFilename(declaredName),
			ContentType:     contentType,
			SizeBytes:       size,
			PreviewKey:      preview.key,
			PreviewType:     preview.contentType,
			PreviewWidth:    preview.width,
			PreviewHeight:   preview.height,
			Width:           preview.sourceWidth,
			Height:          preview.sourceHeight,
			Animated:        animated,
		})
		return err
	})
	if err != nil {
		// The bytes are already stored, and no record says so.
		s.discardStored(ctx, key, keyOrNone(preview.key))
		return nil, fmt.Errorf("attachments: recording the upload: %w", err)
	}

	return fromRow(record), nil
}

// spool writes an upload to a temporary file and reports its true length.
//
// Object stores need the length before the body, and the length a client claims
// is not evidence. Spooling to disk rather than memory means a large upload
// costs disk rather than the server's working set, and many concurrent uploads
// cannot exhaust memory between them.
func (s *Service) spool(body io.Reader) (*os.File, int64, error) {
	file, err := os.CreateTemp(s.spoolDir, "baraza-upload-*")
	if err != nil {
		return nil, 0, fmt.Errorf("attachments: creating a temporary file: %w", err)
	}

	size, err := io.Copy(file, body)
	if err != nil {
		file.Close()
		os.Remove(file.Name())
		return nil, 0, fmt.Errorf("attachments: receiving the upload: %w", err)
	}

	if _, err := file.Seek(0, io.SeekStart); err != nil {
		file.Close()
		os.Remove(file.Name())
		return nil, 0, fmt.Errorf("attachments: rewinding the upload: %w", err)
	}

	return file, size, nil
}

// storageKey derives a key from the file's contents.
//
// Content-addressed so identical uploads share one object, and so a key says
// nothing about who uploaded what or when. Reading the whole file again is the
// cost; it is already on local disk at this point.
func storageKey(file *os.File) (string, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", fmt.Errorf("attachments: rewinding to hash: %w", err)
	}

	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		return "", fmt.Errorf("attachments: hashing the upload: %w", err)
	}

	return hex.EncodeToString(digest.Sum(nil)), nil
}

// safeFilename reduces an uploader's filename to something safe to store and
// hand back.
//
// The name is only ever shown and used to name a download, so nothing here
// affects where the file goes. It still cannot be trusted: a name carrying path
// separators or control characters is a problem for whatever displays it.
func safeFilename(name string) string {
	// Take the last segment under either separator, so "../../etc/passwd" and
	// `..\..\config` both reduce to their final component.
	name = strings.ReplaceAll(name, `\`, "/")
	name = filepath.Base(name)

	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, name)

	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		return "file"
	}

	// Long enough for any real name, short enough not to break a layout.
	if len(name) > 200 {
		name = name[:200]
	}

	return name
}

// Get returns one attachment.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (*Attachment, error) {
	record, err := s.queries.GetAttachment(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("attachments: reading %s: %w", id, err)
	}
	return fromRow(record), nil
}

// Open returns an attachment's content for streaming.
func (s *Service) Open(ctx context.Context, attachment *Attachment) (io.ReadCloser, error) {
	reader, _, err := s.store.Get(ctx, attachment.StorageKey)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("attachments: reading %s: %w", attachment.ID, err)
	}
	return reader, nil
}

// PresignedURL returns a URL the browser can follow straight to the object
// store, or "" when this store cannot issue one and the server must stream it.
func (s *Service) PresignedURL(ctx context.Context, attachment *Attachment, ttl time.Duration) (string, error) {
	return s.store.PresignGet(ctx, attachment.StorageKey, ttl, attachment.Filename)
}

// ForEvent lists the attachments carried by a message.
func (s *Service) ForEvent(ctx context.Context, eventID string) ([]*Attachment, error) {
	records, err := s.queries.ListAttachmentsForEvent(ctx, &eventID)
	if err != nil {
		return nil, fmt.Errorf("attachments: listing for %s: %w", eventID, err)
	}

	list := make([]*Attachment, 0, len(records))
	for _, record := range records {
		list = append(list, fromRow(record))
	}
	return list, nil
}

// Bind attaches uploads to the message that carries them.
//
// Scoped to the uploader and the room, so one person cannot attach another's
// upload to their message, and an attachment cannot be moved once bound. It
// reports how many were bound: a caller that asked for three and bound two has
// been given an identifier that was not theirs to use.
/*
MaxCaption bounds a caption.

Long enough for a sentence or two about a picture, short enough that the field
cannot become a second message body — which matters because a caption is not
searched, not moderated, and not subject to the message length limit.
*/
const MaxCaption = 1000

// ErrCaptionNotYours is returned when captioning somebody else's upload, or
// one already sent.
var ErrCaptionNotYours = errors.New("that attachment is not yours to caption")

/*
Caption records what the sender wrote about one file.

Only before the message is sent, and only the uploader's own: a caption is
written while composing. Editing one after the fact would be editing a message,
which goes through the message-editing path so that it is recorded as an edit.
*/
func (s *Service) Caption(
	ctx context.Context,
	id, uploaderID uuid.UUID,
	caption string,
) error {
	if len([]rune(caption)) > MaxCaption {
		caption = string([]rune(caption)[:MaxCaption])
	}

	affected, err := s.queries.SetAttachmentCaption(ctx, dbgen.SetAttachmentCaptionParams{
		ID:         id,
		UploaderID: &uploaderID,
		Caption:    caption,
	})
	if err != nil {
		return fmt.Errorf("attachments: writing a caption: %w", err)
	}
	if affected == 0 {
		return ErrCaptionNotYours
	}

	return nil
}

func (s *Service) Bind(
	ctx context.Context,
	eventID string,
	roomID uuid.UUID,
	uploaderID uuid.UUID,
	ids []uuid.UUID,
) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}

	if err := s.LimitsNow(ctx).CheckCount(len(ids)); err != nil {
		return 0, err
	}

	bound, err := s.queries.AttachToEvent(ctx, dbgen.AttachToEventParams{
		EventID:       &eventID,
		AttachmentIds: ids,
		UploaderID:    &uploaderID,
		RoomID:        roomID,
	})
	if err != nil {
		return 0, fmt.Errorf("attachments: attaching to %s: %w", eventID, err)
	}

	return bound, nil
}

// CheckBatch reports whether a set of uploads may be carried by one message.
//
// Called before the message is accepted, so a refusal names the limit rather
// than leaving a message posted with files missing from it.
func (s *Service) CheckBatch(ctx context.Context, ids []uuid.UUID) error {
	limits := s.LimitsNow(ctx)
	if err := limits.CheckCount(len(ids)); err != nil {
		return err
	}

	var total int64
	for _, id := range ids {
		attachment, err := s.Get(ctx, id)
		if err != nil {
			return err
		}
		total += attachment.Size
	}

	return limits.CheckTotal(total)
}

func fromRow(row dbgen.Attachment) *Attachment {
	attachment := &Attachment{
		ID:              row.ID,
		StorageKey:      row.StorageKey,
		UploaderAddress: row.UploaderAddress,
		RoomID:          row.RoomID,
		Filename:        row.Filename,
		ContentType:     row.ContentType,
		Size:            row.SizeBytes,
		Caption:         row.Caption,
		Animated:        row.Animated,
	}
	if row.EventID != nil {
		attachment.EventID = *row.EventID
	}
	if row.UploaderID != nil {
		attachment.UploaderID = *row.UploaderID
	}
	if row.OriginServer != nil {
		attachment.OriginServer = *row.OriginServer
	}
	attachment.Fetched = row.FetchedAt != nil
	// Both or neither, which the schema enforces.
	if row.SensitiveSource != nil {
		attachment.SensitiveSource = SensitiveSource(*row.SensitiveSource)
	}
	if row.SensitiveBy != nil {
		attachment.SensitiveBy = *row.SensitiveBy
	}
	if row.PreviewKey != nil {
		attachment.PreviewKey = *row.PreviewKey
	}
	if row.PreviewType != nil {
		attachment.PreviewType = *row.PreviewType
	}
	if row.PreviewWidth != nil {
		attachment.PreviewWidth = int(*row.PreviewWidth)
	}
	if row.PreviewHeight != nil {
		attachment.PreviewHeight = int(*row.PreviewHeight)
	}
	if row.Width != nil {
		attachment.Width = int(*row.Width)
	}
	if row.Height != nil {
		attachment.Height = int(*row.Height)
	}
	attachment.CreatedAt = row.CreatedAt
	return attachment
}

// previewResult is what preview generation produced, with every field nil when
// no preview was made.
type previewResult struct {
	key *string
	// data is the preview itself, for storing it again.
	data         []byte
	contentType  *string
	width        *int32
	height       *int32
	sourceWidth  *int32
	sourceHeight *int32
}

// makePreview generates and stores a reduced version of an image.
//
// Every failure is swallowed deliberately. A preview is a convenience: an
// attachment without one still downloads, still displays once fetched, and
// still shows its name and size. Failing the upload because a reduced copy
// could not be made would turn a cosmetic problem into a lost file — and a
// malformed image, which is precisely where generation fails, is also precisely
// where someone most wants the original preserved for inspection.
func (s *Service) makePreview(
	ctx context.Context,
	spooled *os.File,
	contentType string,
	animated bool,
) previewResult {
	var result previewResult

	if !CanThumbnail(contentType) {
		return result
	}

	if _, err := spooled.Seek(0, io.SeekStart); err != nil {
		return result
	}

	// The source dimensions are worth recording even when the preview itself
	// fails, so a client can still reserve the right space.
	if config, _, err := image.DecodeConfig(spooled); err == nil {
		width, height := int32(config.Width), int32(config.Height)
		result.sourceWidth, result.sourceHeight = &width, &height
	}

	// An animation gets dimensions but no preview. A thumbnail is a still
	// frame, and a timeline showing it in place of the animation removes the
	// one thing about a GIF that matters.
	if animated {
		return result
	}

	if _, err := spooled.Seek(0, io.SeekStart); err != nil {
		return result
	}

	// Bounded, so a sidecar that stops answering cannot hold an upload open.
	// The upload itself is already stored by this point either way: a preview
	// is a convenience, and losing one must never lose the file.
	processCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	thumbnail, err := s.processor.Process(processCtx, spooled, contentType)
	if err != nil {
		if !errors.Is(err, ErrNotThumbnailable) {
			// A configured sidecar that is unreachable is worth an operator
			// seeing, where an ordinary PDF having no preview is not.
			s.log.Debug("cannot generate a preview", "error", err)
		}
		return result
	}

	// Content-addressed like the original, so two identical previews share one
	// object and a key discloses nothing.
	digest := sha256.Sum256(thumbnail.Data)
	key := "preview/" + hex.EncodeToString(digest[:])

	if err := s.store.Put(ctx, key, bytes.NewReader(thumbnail.Data),
		int64(len(thumbnail.Data)), thumbnail.ContentType); err != nil {
		return result
	}

	width, height := int32(thumbnail.Width), int32(thumbnail.Height)
	result.key = &key
	result.data = thumbnail.Data
	result.contentType = &thumbnail.ContentType
	result.width, result.height = &width, &height

	return result
}

// OpenPreview returns an attachment's reduced version for streaming.
func (s *Service) OpenPreview(ctx context.Context, attachment *Attachment) (io.ReadCloser, error) {
	if !attachment.HasPreview() {
		return nil, ErrNotFound
	}

	reader, _, err := s.store.Get(ctx, attachment.PreviewKey)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("attachments: reading the preview of %s: %w", attachment.ID, err)
	}

	return reader, nil
}

/*
Delete removes an attachment and, when nothing else needs them, its bytes,
returning how much room that made.

The storage key is content-derived, so two people uploading the same file share
one stored object. Deleting one person's attachment must therefore not remove
the object another still points at, which is why this cannot simply delete the
key.

Nothing is freed while something else points at the bytes, nor for a file from
another server whose bytes were never copied here.
*/
func (s *Service) Delete(ctx context.Context, id uuid.UUID) (int64, error) {
	return s.delete(ctx, id, false)
}

// Remove deletes one file from a message that stays, as Delete does, and has
// the message remember that it did.
func (s *Service) Remove(ctx context.Context, id uuid.UUID) (int64, error) {
	return s.delete(ctx, id, true)
}

func (s *Service) delete(ctx context.Context, id uuid.UUID, remember bool) (int64, error) {
	attachment, err := s.Get(ctx, id)
	if err != nil {
		return 0, err
	}

	// The record goes first. Once it is gone the attachment is unreachable,
	// which is what the requirement asks for; the bytes are housekeeping, and
	// must not go while this could still be undone. The database queues them as
	// it goes, so they are removed even if this stops here.
	if remember {
		err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			return removeUnheld(ctx, s.queries.WithTx(tx), attachment)
		})
	} else {
		var deleted int64
		if deleted, err = s.queries.DeleteAttachment(ctx, id); err == nil && deleted == 0 {
			err = ErrNotFound
		}
	}
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrHeld) {
		return 0, err
	}
	if err != nil {
		return 0, fmt.Errorf("attachments: deleting %s: %w", id, err)
	}
	if s.releaseBytes(ctx, attachment.StorageKey, attachment.PreviewKey) {
		return attachment.Size, nil
	}
	return 0, nil
}

// removeUnheld deletes a file nothing else needs, and has its message remember
// it. The file is locked before what needs it is asked, so nothing can begin to
// in between.
func removeUnheld(ctx context.Context, queries *dbgen.Queries, attachment *Attachment) error {
	if _, err := queries.LockAttachment(ctx, attachment.ID); errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	eventID, err := queries.DeleteUnheldAttachment(ctx, attachment.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrHeld
	}
	if err != nil || eventID == nil {
		return err
	}
	return queries.RememberRemovedFile(ctx, dbgen.RememberRemovedFileParams{
		EventID: *eventID, FileGroup: string(GroupOf(Kind(attachment.ContentType, attachment.Filename))),
	})
}

// releaseTimeout bounds removing bytes nothing uses, which no longer stops
// when whoever asked goes away.
const releaseTimeout = time.Minute

/*
releaseBytes removes a file's bytes and its preview's where nothing points at
them any more, saying whether this is what removed the file's.

Asked and removed under the lock recordStored takes, so a file recorded
meanwhile is either found here or finds the bytes gone and stores them again.
Asking the store under the lock is also what lets only one of several deletions
at once say that it freed them.

Failures are logged rather than returned. The attachment is already gone as far
as anyone can tell, and its bytes stay on the queue they are taken off here, for
ReclaimQueued to try again.
*/
func (s *Service) releaseBytes(ctx context.Context, key, previewKey string) (freed bool) {
	freed, err := s.release(ctx, key, previewKey)
	if err != nil {
		s.log.Error("cannot remove a stored file nothing uses", "key", key, "error", err)
	}
	return freed
}

// release is releaseBytes for a caller that needs to know whether it failed.
func (s *Service) release(ctx context.Context, key, previewKey string) (freed bool, err error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseTimeout)
	defer cancel()

	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		queries := s.queries.WithTx(tx)
		if err := lockStored(ctx, queries, key, previewKey); err != nil {
			return err
		}
		if err := queries.DequeueStorageDeletions(ctx, []string{key, previewKey}); err != nil {
			return err
		}
		removed, err := s.removeUnused(ctx, queries, key)
		if err != nil {
			return err
		}
		freed = removed
		// A preview is content-addressed too, and two attachments of the same
		// image share one, so it is asked about in the same way.
		if previewKey != "" {
			_, err = s.removeUnused(ctx, queries, previewKey)
		}
		return err
	})
	return freed, err
}

// discardStored removes bytes that were stored and never recorded, unless
// something else uses them. Queued first, as a deleted record's are.
func (s *Service) discardStored(ctx context.Context, key, previewKey string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseTimeout)
	defer cancel()
	if err := s.queries.QueueStorageDeletions(ctx, []string{key, previewKey}); err != nil {
		s.log.Error("cannot queue a stored file nothing uses", "key", key, "error", err)
	}
	s.releaseBytes(ctx, key, previewKey)
}

// removeUnused removes one stored object unless a file points at it, saying
// whether there was one to remove. The caller holds the object.
func (s *Service) removeUnused(ctx context.Context, queries *dbgen.Queries, key string) (bool, error) {
	if used, err := queries.StoredObjectInUse(ctx, key); err != nil || used {
		return false, err
	}
	if _, err := s.store.Stat(ctx, key); errors.Is(err, storage.ErrNotFound) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	err := s.store.Delete(ctx, key)
	return err == nil, err
}

// refusalsInARow is how many removals may fail one after another before a pass
// takes it that the store is at fault, and leaves the rest for the next.
const refusalsInARow = 5

/*
ReclaimQueued removes stored objects whose record went without them: the bytes
of a file that could not be removed when it was deleted, and the pieces of
uploads that went with an account or a room. Each leaves the queue once it is
gone, so a store having a bad moment is tried again next time. One that cannot
be removed goes behind the rest, which it would otherwise hold up for good.
*/
func (s *Service) ReclaimQueued(ctx context.Context, limit int32) (int, error) {
	keys, err := s.queries.ListStorageDeletions(ctx, limit)
	if err != nil {
		return 0, fmt.Errorf("attachments: listing queued objects: %w", err)
	}
	removed, refused := 0, 0
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return removed, err
		}
		freed, err := s.release(ctx, key, "")
		if freed {
			removed++
		}
		if err == nil {
			refused = 0
			continue
		}
		s.log.Error("cannot remove a stored file nothing uses", "key", key, "error", err)
		if postponed := s.queries.PostponeStorageDeletion(ctx, key); postponed != nil {
			return removed, fmt.Errorf("attachments: postponing a queued object: %w", postponed)
		}
		if refused++; refused == refusalsInARow {
			return removed, fmt.Errorf("attachments: %d queued objects in a row could not be removed: %w", refused, err)
		}
	}
	return removed, nil
}

// lockStored holds a file's bytes and its preview's until the transaction ends.
// The file always comes first, so two callers can never each hold what the
// other is waiting for.
func lockStored(ctx context.Context, queries *dbgen.Queries, key, previewKey string) error {
	if err := queries.LockStoredObject(ctx, key); err != nil || previewKey == "" {
		return err
	}
	return queries.LockStoredObject(ctx, previewKey)
}

/*
recordStored writes a record that points at bytes already stored.

They were stored some time ago, making a preview being slow, and until the
record exists nothing here needs them: the last other file using them may have
been deleted since, and taken them along. Under the lock a deletion removes
them with, whatever has gone is stored again before the record is written.
*/
func (s *Service) recordStored(
	ctx context.Context,
	spooled io.ReadSeeker, key string, size int64, contentType string,
	preview previewResult,
	record func(*dbgen.Queries) error,
) error {
	restore := func(key string, body io.ReadSeeker, size int64, contentType string) error {
		if _, err := s.store.Stat(ctx, key); !errors.Is(err, storage.ErrNotFound) {
			return err
		}
		if _, err := body.Seek(0, io.SeekStart); err != nil {
			return err
		}
		return s.store.Put(ctx, key, body, size, contentType)
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		queries := s.queries.WithTx(tx)
		previewKey := keyOrNone(preview.key)
		if err := lockStored(ctx, queries, key, previewKey); err != nil {
			return err
		}
		if err := restore(key, spooled, size, contentType); err != nil {
			return fmt.Errorf("storing it again: %w", err)
		}
		if previewKey != "" {
			if err := restore(previewKey, bytes.NewReader(preview.data), int64(len(preview.data)), *preview.contentType); err != nil {
				return fmt.Errorf("storing its preview again: %w", err)
			}
		}
		return record(queries)
	})
}

// RemovedFrom is the type of each file deleted from a message that stayed.
func (s *Service) RemovedFrom(ctx context.Context, eventID string) ([]string, error) {
	rows, err := s.queries.ListRemovedFiles(ctx, eventID)
	if err != nil {
		return nil, fmt.Errorf("attachments: reading what was removed from a message: %w", err)
	}
	var removed []string
	for _, row := range rows {
		removed = append(removed, slices.Repeat([]string{row.FileGroup}, int(row.Files))...)
	}
	return removed, nil
}

// DeleteForEvent removes every attachment a message carried.
//
// Called when a message is deleted, so that removing a message removes what it
// carried rather than leaving the files reachable by anyone who kept a link.
func (s *Service) DeleteForEvent(ctx context.Context, eventID string) error {
	files, err := s.ForEvent(ctx, eventID)
	if err != nil {
		return err
	}
	ids := make([]uuid.UUID, 0, len(files))
	for _, file := range files {
		ids = append(ids, file.ID)
	}
	return s.DeleteAll(ctx, ids)
}

// DeleteAll deletes several files, going on past one that cannot be. One that
// has gone already is what was wanted.
func (s *Service) DeleteAll(ctx context.Context, ids []uuid.UUID) error {
	var failed []error
	for _, id := range ids {
		if _, err := s.Delete(ctx, id); err != nil && !errors.Is(err, ErrNotFound) {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

// ReclaimOrphans removes uploads that never became part of a message.
//
// One on a message scheduled for later is kept until that message has gone.
//
// An attachment is uploaded before the message that carries it, so one that is
// never sent leaves a row and an object behind. Someone who picks a file and
// then changes their mind is the ordinary case, not an attack, and this is the
// cost of letting them do that.
//
// olderThan should be comfortably longer than a slow upload followed by a
// person taking their time: reclaiming an attachment somebody is about to send
// would lose it. Returns how many were removed.
func (s *Service) ReclaimOrphans(ctx context.Context, olderThan time.Duration, limit int32) (int, error) {
	orphans, err := s.queries.DeleteOrphanedAttachments(ctx, dbgen.DeleteOrphanedAttachmentsParams{
		CreatedAt: time.Now().Add(-olderThan),
		Limit:     limit,
	})
	if err != nil {
		return 0, fmt.Errorf("attachments: removing orphans: %w", err)
	}
	for _, orphan := range orphans {
		s.releaseBytes(ctx, orphan.StorageKey, keyOrNone(orphan.PreviewKey))
	}
	return len(orphans), nil
}

// ReclaimDeleted removes files left on messages that were deleted or have
// expired, up to a limit, returning how many. A message is emptied before its
// files are removed, so a server that stops in between leaves them.
func (s *Service) ReclaimDeleted(ctx context.Context, limit int32) (int, error) {
	left, err := s.queries.DeleteAttachmentsOfDeletedMessages(ctx, limit)
	if err != nil {
		return 0, fmt.Errorf("attachments: removing the files of deleted messages: %w", err)
	}
	for _, file := range left {
		s.releaseBytes(ctx, file.StorageKey, keyOrNone(file.PreviewKey))
	}
	return len(left), nil
}

func keyOrNone(key *string) string {
	if key == nil {
		return ""
	}
	return *key
}
