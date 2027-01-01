package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/labstack/echo/v5"

	"github.com/AnoRebel/baraza/server/internal/attachments"
	"github.com/AnoRebel/baraza/server/internal/audit"
	"github.com/AnoRebel/baraza/server/internal/authz"
	"github.com/AnoRebel/baraza/server/internal/realtime"
	"github.com/AnoRebel/baraza/server/internal/rooms"
	"github.com/AnoRebel/baraza/server/internal/settings"
)

// presignedLifetime is how long a redirect to the object store stays valid.
//
// Deliberately very short. A presigned URL is a bearer token: anyone holding it
// can fetch the file, whatever happens to the room's membership in the
// meantime, and the object store has no idea who the person is. This is long
// enough for the browser that was just authorised to follow the redirect it was
// given, and too short to be worth passing on.
//
// The requirement is that a download link be bound to the authorised person.
// An object store's presigned URL cannot be — so the redirect is issued per
// request, after the check, rather than handed out as a shareable link.
const presignedLifetime = 30 * time.Second

// attachmentResponse is the public shape of an attachment.
type attachmentResponse struct {
	ID       string `json:"id"`
	Filename string `json:"filename"`
	// ContentType is what the server detected, not what the uploader declared.
	ContentType string `json:"contentType"`
	Size        int64  `json:"size"`
	// URL is where to fetch it. Always this server: a presigned redirect is
	// issued at request time rather than handed out here, so a link cannot
	// outlive the permission that granted it.
	URL string `json:"url"`
	// Renderable says whether a client can expect to display this inline,
	// which saves it guessing from the type.
	Renderable bool `json:"renderable"`
	// Kind says how to display it: "image", "video", "audio", "pdf", "text",
	// "markdown", or "" for anything only downloadable. Decided here so every
	// client makes the same choice, and so markdown — which has no magic bytes
	// and is detected as plain text — is recognised once rather than by each
	// client guessing from a filename.
	Kind string `json:"kind,omitempty"`
	// PreviewURL is a reduced version, where one exists. Empty otherwise, and
	// a client then shows the name, size and type instead of a broken image.
	PreviewURL string `json:"previewUrl,omitempty"`
	// Width and Height are the original's dimensions where known, so a client
	// can reserve the right space and the conversation does not jump as
	// attachments arrive.
	Width  int `json:"width,omitempty"`
	Height int `json:"height,omitempty"`
	// Animated says the image moves, so a client shows the file itself rather
	// than the still preview of its first frame.
	Animated bool `json:"animated,omitempty"`
	// Caption is what the sender wrote about this file, which is per
	// attachment so several sent together can each say something different.
	Caption string `json:"caption,omitempty"`
	// Origin is the server whose member sent this, for a file from elsewhere,
	// and Held says its bytes are here yet. One not held is copied the first
	// time anybody opens it, which a client can say rather than look stuck.
	Origin     string `json:"origin,omitempty"`
	Held       bool   `json:"held"`
	UploadedBy string `json:"uploadedBy"`
	UploadedAt string `json:"uploadedAt"`

	/*
		Sensitive says this media should arrive obscured, with the viewer
		choosing whether to see it.

		A flag rather than a withheld URL. The file is still fetchable by
		anybody who may read the room — obscuring is about not showing somebody
		something they did not ask to see, not about access control, and
		pretending otherwise would be security theatre over a URL the viewer is
		entitled to.
	*/
	Sensitive bool `json:"sensitive,omitempty"`
	// SensitiveSource says who decided, so a client can tell an uploader that
	// their own mark is theirs to lift and a moderator's is not.
	SensitiveSource string `json:"sensitiveSource,omitempty"`
}

func attachmentResponseOf(attachment *attachments.Attachment) attachmentResponse {
	previewURL := ""
	if attachment.HasPreview() {
		previewURL = "/api/attachments/" + attachment.ID.String() + "/preview"
	}

	return attachmentResponse{
		ID:          attachment.ID.String(),
		Kind:        attachments.Kind(attachment.ContentType, attachment.Filename),
		Filename:    attachment.Filename,
		ContentType: attachment.ContentType,
		Size:        attachment.Size,
		URL:         "/api/attachments/" + attachment.ID.String(),
		Renderable:  attachments.IsRenderable(attachment.ContentType),
		PreviewURL:  previewURL,
		Width:       attachment.Width,
		Height:      attachment.Height,
		Caption:     attachment.Caption,
		Animated:    attachment.Animated,
		Origin:      attachment.OriginServer,
		Held:        attachment.OriginServer == "" || attachment.Fetched,
		UploadedBy:  attachment.UploaderAddress,
		UploadedAt:  attachment.CreatedAt.UTC().Format(time.RFC3339),

		Sensitive:       attachment.Sensitive(),
		SensitiveSource: string(attachment.SensitiveSource),
	}
}

// limitsResponse tells a client what it may upload.
//
// Sent so a client can refuse a file before spending someone's bandwidth on it.
// The server checks again regardless: this is a courtesy, not a control.
type limitsResponse struct {
	MaxFileSize    int64    `json:"maxFileSize"`
	MaxMessageSize int64    `json:"maxMessageSize"`
	MaxPerMessage  int      `json:"maxPerMessage"`
	AllowedTypes   []string `json:"allowedTypes"`
	BlockedTypes   []string `json:"blockedTypes"`
	// Quota is what the caller's files may occupy, zero for no quota, and
	// Used is what they occupy now, uploads in progress included.
	Quota int64 `json:"quota"`
	Used  int64 `json:"used"`
	// PieceBytes is the size to send a file in, for the upload in pieces.
	PieceBytes int `json:"pieceBytes"`
}

func (s *Server) handleAttachmentLimits(c *echo.Context) error {
	ctx := c.Request().Context()
	user, _ := currentUser(c)
	limits := s.attachments.LimitsNow(ctx)

	used, err := s.usedBy(ctx, user.ID)
	if err != nil {
		return err
	}

	return c.JSON(http.StatusOK, limitsResponse{
		MaxFileSize:    limits.MaxFileSize,
		MaxMessageSize: limits.MaxMessageSize,
		MaxPerMessage:  limits.MaxPerMessage,
		AllowedTypes:   limits.AllowedTypes,
		BlockedTypes:   limits.BlockedTypes,
		Quota:          s.limitFor(ctx, settings.FilesQuotaPerPersonBytes),
		Used:           used,
		PieceBytes:     s.pieceBytes(ctx),
	})
}

// answerWhenDrawn lets an answer take as long as the picture it is about.
// Pictures are drawn two at a time, so one may wait for the others longer than
// an answer may take, and would be stored with nobody told.
func answerWhenDrawn(c *echo.Context) {
	_ = http.NewResponseController(c.Response()).SetWriteDeadline(time.Time{})
}

// coverReadTimeout is how long a cover may take to be read once it is drawn.
const coverReadTimeout = 5 * time.Minute

// handleUploadAttachment accepts a file for a room.
//
// Uploaded before the message that carries it, so that a refusal costs the
// sender nothing but the upload, and a failed send does not lose the file.
func (s *Server) handleUploadAttachment(c *echo.Context) error {
	user, _ := currentUser(c)
	ctx := c.Request().Context()

	roomID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "no such room")
	}

	// Membership is checked before a byte is read: someone who cannot post to a
	// room must not be able to use it as storage.
	if _, err := s.rooms.RequireMembership(ctx, roomID, user.ID); err != nil {
		return roomError(err)
	}

	answerWhenDrawn(c)
	file, err := c.FormFile("file")
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "the request carried no file")
	}

	// Checked against the declared size before a byte is stored, so the limit
	// is a limit rather than a threshold that is always slightly exceeded.
	// The size is the multipart header's, which the service verifies as it
	// reads — this is the cheap refusal, not the authoritative one.
	if err := s.withinStorageLimit(ctx, file.Size); err != nil {
		return err
	}
	if err := s.withinPersonQuota(ctx, user.ID, file.Size); err != nil {
		return err
	}

	body, err := file.Open()
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "the uploaded file could not be read")
	}
	defer body.Close()

	attachment, err := s.attachments.Upload(
		ctx, roomID, user.ID, s.rooms.UserAddress(user.Username), file.Filename, body,
	)
	if err != nil {
		return attachmentError(err)
	}

	return c.JSON(http.StatusCreated, attachmentResponseOf(attachment))
}

/*
fileToServe is the file a request names, once whoever asks is known to be
allowed its bytes. Every way of fetching a file by its id goes through here, on
every request: knowing an id is not authorisation, and a preview is a smaller
copy of the same content.

A file on a message is governed by its conversation, and is not for an API token
that may not read channels. One on no message, not sent
yet or waiting for its time, is its uploader's alone, and to anybody else is
answered as an id that names nothing. An event's cover is on no message either,
and is seen by whoever sees the event.

One on a message that was deleted or has expired is nobody's from that moment,
though its removal may still be to come.
*/
func (s *Server) fileToServe(c *echo.Context) (*attachments.Attachment, error) {
	user, _ := currentUser(c)
	ctx := c.Request().Context()

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return nil, attachmentError(attachments.ErrNotFound)
	}
	attachment, err := s.attachments.Get(ctx, id)
	if err != nil {
		return nil, attachmentError(err)
	}

	if attachment.EventID == "" && attachment.UploaderID != user.ID && !s.coverVisible(c, id) {
		return nil, attachmentError(attachments.ErrNotFound)
	}
	if _, err := s.rooms.RequireMembership(ctx, attachment.RoomID, user.ID); err != nil && !s.coverVisible(c, id) {
		return nil, roomError(err)
	}
	if attachment.EventID != "" {
		if !tokenMayRead(c) {
			return nil, mayNotRead(c)
		}
		// As reading the message it is on asks.
		if decision := currentPermissions(c).AllowsChannel(authz.PermChannelRead, attachment.RoomID); !decision.Allowed {
			return nil, echo.NewHTTPError(http.StatusForbidden, decision.Error())
		}
		if gone, err := s.messageGone(ctx, attachment.EventID); err != nil {
			return nil, err
		} else if gone {
			return nil, attachmentError(attachments.ErrNotFound)
		}
	}
	return s.copiedHere(ctx, attachment)
}

// handleDownloadAttachment serves an attachment to someone allowed to read it.
func (s *Server) handleDownloadAttachment(c *echo.Context) error {
	ctx := c.Request().Context()

	attachment, err := s.fileToServe(c)
	if err != nil {
		return err
	}

	// Where the object store can serve the bytes itself, hand the transfer over
	// rather than streaming a large file through this process.
	//
	// Only for a request that is not a range request. A media element seeking
	// through a video would be redirected on every range, each hop costing a
	// signature and a round trip, and Range headers do not always survive a
	// redirect — so those are streamed here, where the range is handled
	// directly.
	if c.Request().Header.Get("Range") == "" {
		if url, err := s.attachments.PresignedURL(ctx, attachment, presignedLifetime); err == nil && url != "" {
			// Never cached: the URL carries its own authorisation and expires
			// in seconds, so a cache holding it would serve a stale token to
			// whoever asked next.
			c.Response().Header().Set("Cache-Control", "private, no-store")
			return c.Redirect(http.StatusFound, url)
		}
	}

	reader, err := s.attachments.Open(ctx, attachment)
	if err != nil {
		return attachmentError(err)
	}
	defer reader.Close()

	setInertHeaders(c, attachment)

	// A media element asks for byte ranges: it fetches the header to learn the
	// duration, then seeks. Answering every range request with the whole file
	// leaves it unable to seek, and some browsers will not even report a
	// duration without range support. ServeContent handles this properly when
	// the reader can seek, which the filesystem store's file can.
	if seeker, ok := reader.(io.ReadSeeker); ok {
		http.ServeContent(
			c.Response(), c.Request(),
			attachment.Filename, attachment.CreatedAt, seeker,
		)
		return nil
	}

	return c.Stream(http.StatusOK, attachments.ServingType(attachment.ContentType), reader)
}

// setInertHeaders makes a browser store an attachment rather than act on it.
//
// An attachment is content someone else uploaded, served from the application's
// own origin. Without these, an HTML or SVG file would run script with the
// application's cookies available to it. Each header covers a different way
// that happens, so they are set together:
//
//   - nosniff stops the browser from second-guessing the declared type;
//   - the disposition makes it a download rather than a page;
//   - the sandbox policy strips script, plugins and same-origin privileges from
//     anything that is rendered anyway;
//   - frame-ancestors keeps it from being embedded back into the application.
func setInertHeaders(c *echo.Context, attachment *attachments.Attachment) {
	header := c.Response().Header()

	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("X-Frame-Options", "DENY")
	// Attachments are private to a room, so no shared cache may keep one.
	header.Set("Cache-Control", "private, max-age=0, no-store")

	// The type the browser is told about, which for active content is
	// deliberately not the type it really is.
	header.Set("Content-Type", attachments.ServingType(attachment.ContentType))

	// Media plays rather than downloads. "inline" is safe here only because the
	// type above is inert for anything a browser would act on: an SVG or an
	// HTML file is already being served as application/octet-stream by the time
	// it reaches this line, and that downloads whatever the disposition says.
	if playsInline(attachment.ContentType) {
		header.Set("Content-Disposition", inlineDisposition(attachment.Filename))
		// Says seeking is possible, which a media element checks before it will
		// offer a seek bar.
		header.Set("Accept-Ranges", "bytes")

		// Deliberately without "sandbox". A sandbox directive on a response
		// puts the resource in an opaque origin, and a media or image element
		// then refuses to load it at all — the request simply hangs, with no
		// error to explain why. The remaining directives still stop this being
		// treated as a document; what makes it safe to relax is that only
		// audio, video and raster images reach this branch, none of which can
		// execute. Everything else keeps the stricter policy below.
		header.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		return
	}

	// Anything that is not plainly media is treated as hostile: sandboxed into
	// an opaque origin, unable to load anything, and unable to be framed.
	header.Set("Content-Security-Policy", "default-src 'none'; sandbox; frame-ancestors 'none'")

	header.Set("Content-Disposition", downloadDisposition(attachment.Filename))

	if attachment.Size > 0 {
		header.Set("Content-Length", strconv.FormatInt(attachment.Size, 10))
	}
}

// playsInline reports whether a browser should render this where it stands
// rather than save it.
//
// Only audio, video and images: types a media or image element handles, none of
// which execute. Everything else keeps the attachment disposition.
func playsInline(contentType string) bool {
	if contentType == "image/svg+xml" {
		// An image by type, a document by capability. Downloaded, never shown.
		return false
	}

	return strings.HasPrefix(contentType, "audio/") ||
		strings.HasPrefix(contentType, "video/") ||
		strings.HasPrefix(contentType, "image/")
}

// inlineDisposition names a file that is displayed rather than saved.
//
// The name still matters: it is what a browser suggests should the person
// choose to save it after all.
func inlineDisposition(filename string) string {
	return "inline" + strings.TrimPrefix(downloadDisposition(filename), "attachment")
}

// contentDisposition names the download, with the filename escaped.
//
// Both spellings are sent: the quoted form for older clients, and the RFC 5987
// form so a name outside ASCII survives. A quote or a backslash in the name
// would end the header value early, so they are removed rather than escaped.
func downloadDisposition(filename string) string {
	if filename == "" {
		filename = "file"
	}

	ascii := make([]rune, 0, len(filename))
	for _, r := range filename {
		switch {
		case r < 0x20, r == 0x7f, r == '"', r == '\\':
			// Dropped: these end the header value or confuse a parser.
		case r > 0x7e:
			ascii = append(ascii, '_')
		default:
			ascii = append(ascii, r)
		}
	}

	fallback := string(ascii)
	if fallback == "" {
		fallback = "file"
	}

	return fmt.Sprintf("attachment; filename=%q; filename*=UTF-8''%s",
		fallback, urlEncode(filename))
}

// urlEncode percent-encodes a filename for the RFC 5987 header form.
func urlEncode(s string) string {
	const hex = "0123456789ABCDEF"

	encoded := make([]byte, 0, len(s))
	for _, b := range []byte(s) {
		// Unreserved characters per RFC 5987, which need no encoding.
		if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') ||
			b == '-' || b == '.' || b == '_' || b == '~' {
			encoded = append(encoded, b)
			continue
		}
		encoded = append(encoded, '%', hex[b>>4], hex[b&0x0f])
	}

	return string(encoded)
}

// attachmentError turns a service error into the right HTTP response.
//
// A limit refusal says which limit was exceeded and by how much, because a
// bare "too large" leaves someone guessing whether to compress the file or
// send fewer of them.
func attachmentError(err error) error {
	var limitErr *attachments.LimitError
	if errors.As(err, &limitErr) {
		status := http.StatusRequestEntityTooLarge
		if limitErr.Detail != "" {
			// A refused type is not a size problem.
			status = http.StatusUnsupportedMediaType
		}
		return echo.NewHTTPError(status, limitErr.Error())
	}

	if errors.Is(err, attachments.ErrNotFound) {
		return echo.NewHTTPError(http.StatusNotFound, "no such attachment")
	}

	return err
}

// handleAttachmentPreview serves the reduced version of an attachment.
//
// Separate from the attachment itself so that a conversation full of images
// costs a few kilobytes each rather than the originals, which is the difference
// between usable and unusable on metered mobile data.
func (s *Server) handleAttachmentPreview(c *echo.Context) error {
	ctx := c.Request().Context()

	attachment, err := s.fileToServe(c)
	if err != nil {
		return err
	}

	/*
		Media marked sensitive is served obscured unless the viewer asks for
		it, and the obscuring happens here rather than in the client.

		A CSS blur would hand the browser the real image and ask it to draw it
		out of focus — undone in one click of the developer tools, and sitting
		in the cache in full regardless. What goes over the wire instead is a
		placeholder with the detail averaged out of it, which cannot be
		recovered because it was never sent.

		?reveal=1 is what a viewer's click sends. It is not a security boundary
		and does not pretend to be one: anybody entitled to read this room may
		fetch the real preview, exactly as they always could. What it buys is
		that the detail does not arrive unless somebody asked, which is what
		obscuring is for.
	*/
	if attachment.Sensitive() &&
		s.obscureSensitiveMedia(ctx) &&
		c.QueryParam("reveal") == "" {
		return s.streamObscured(c, ctx, attachment)
	}

	reader, err := s.attachments.OpenPreview(ctx, attachment)
	if err != nil {
		return attachmentError(err)
	}
	defer reader.Close()

	header := c.Response().Header()
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Security-Policy", "default-src 'none'; sandbox; frame-ancestors 'none'")
	header.Set("X-Frame-Options", "DENY")
	// A preview is displayed inline — that is its purpose — so it carries no
	// attachment disposition. That is safe because a preview is always an image
	// this server encoded itself, never the bytes somebody uploaded.
	//
	// Kept only by somebody who asked for it uncovered. Whoever did not would
	// find it again, uncovered, at the address its cover has once it is marked.
	header.Set("Cache-Control", "private, no-store")
	if c.QueryParam("reveal") != "" {
		header.Set("Cache-Control", "private, max-age=300")
	}

	return c.Stream(http.StatusOK, attachment.PreviewType, reader)
}

/*
copiedHere makes sure a file from another server has its bytes here before it
is served, copying them on first view, and returns it as it now stands.
*/
func (s *Server) copiedHere(ctx context.Context, attachment *attachments.Attachment) (*attachments.Attachment, error) {
	if attachment.OriginServer == "" {
		return attachment, nil
	}
	room, err := s.rooms.ByID(ctx, attachment.RoomID)
	if err != nil {
		return nil, roomError(err)
	}
	if err := s.ensureCopied(ctx, room, attachment); err != nil {
		return nil, copyError(err)
	}
	return s.attachments.Get(ctx, attachment.ID)
}

/*
describeUploads says what a sender's uploads are, for the content of the
message that will carry them.

Each must be the sender's own, in this room, and not already sent — the same
scope binding applies — so a message cannot describe somebody else's file, and
one that names a file it may not carry is refused rather than posted without
it.
*/
func (s *Server) describeUploads(
	ctx context.Context,
	uploaderID, roomID uuid.UUID,
	ids []uuid.UUID,
) ([]rooms.FileRef, error) {
	files := make([]rooms.FileRef, 0, len(ids))
	for _, id := range ids {
		attachment, err := s.attachments.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		if attachment.UploaderID != uploaderID || attachment.RoomID != roomID || attachment.EventID != "" {
			return nil, attachments.ErrNotFound
		}
		files = append(files, fileRefOf(attachment))
	}
	return files, nil
}

// fileRefOf is the description of a file that travels in a message.
func fileRefOf(attachment *attachments.Attachment) rooms.FileRef {
	return rooms.FileRef{
		ID:          attachment.ID.String(),
		Filename:    attachment.Filename,
		ContentType: attachment.ContentType,
		Size:        attachment.Size,
		// The storage key is the content's SHA-256, which is what makes it
		// usable as a digest here.
		SHA256:  attachment.StorageKey,
		Width:   attachment.Width,
		Height:  attachment.Height,
		Caption: attachment.Caption,
	}
}

// parseAttachmentIDs turns the identifiers a client sent into UUIDs.
//
// A malformed identifier is refused rather than skipped: silently dropping one
// would post a message missing a file the sender believed they had attached.
func parseAttachmentIDs(raw []string) ([]uuid.UUID, error) {
	if len(raw) == 0 {
		return nil, nil
	}

	ids := make([]uuid.UUID, 0, len(raw))
	for _, value := range raw {
		id, err := uuid.Parse(value)
		if err != nil {
			return nil, echo.NewHTTPError(http.StatusBadRequest,
				"an attachment identifier could not be read")
		}
		ids = append(ids, id)
	}

	return ids, nil
}

type captionRequest struct {
	Caption string `json:"caption"`
}

/*
handleCaptionAttachment records what the sender wrote about one file.

Per attachment rather than per message. Sending several pictures with a line
about each is the ordinary case, and a message body cannot say which line goes
with which picture.

Only before the message is sent: after that, changing what was said is editing
a message, which goes through the editing path so it is recorded as an edit.
*/
func (s *Server) handleCaptionAttachment(c *echo.Context) error {
	user, _ := currentUser(c)

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "no such attachment")
	}

	var request captionRequest
	if err := c.Bind(&request); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "the request body could not be read")
	}

	err = s.attachments.Caption(c.Request().Context(), id, user.ID, request.Caption)
	if errors.Is(err, attachments.ErrCaptionNotYours) {
		// Reported as missing rather than forbidden: whether somebody else's
		// attachment exists is not this caller's to learn.
		return echo.NewHTTPError(http.StatusNotFound, "no such attachment")
	}
	if err != nil {
		return err
	}

	return c.NoContent(http.StatusNoContent)
}

type markSensitiveRequest struct {
	Sensitive bool `json:"sensitive"`
}

/*
handleMarkSensitive marks or unmarks media as sensitive.

Open to the uploader for their own files and to moderators for anybody's, which
is what makes this work on a server with no classifier configured: the two
parties who can see the file are the two who can mark it.

Marking is not access control. Anybody who may read the room may still fetch
the file; what changes is whether a client shows it without being asked. Making
it access control would mean a URL somebody is entitled to pretending to be one
they are not, which protects nobody and confuses everybody.
*/
func (s *Server) handleMarkSensitive(c *echo.Context) error {
	user, _ := currentUser(c)
	ctx := c.Request().Context()

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "no such attachment")
	}

	var request markSensitiveRequest
	if err := c.Bind(&request); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "the request body could not be read")
	}

	attachment, err := s.attachments.Get(ctx, id)
	if err != nil {
		return attachmentError(err)
	}
	// Not sent yet, so its uploader's alone, as in fileToServe.
	if attachment.EventID == "" && attachment.UploaderID != user.ID && !s.coverVisible(c, id) {
		return attachmentError(attachments.ErrNotFound)
	}

	// Readable by this person, or somebody could mark files in rooms they
	// cannot see — and learn which identifiers exist by which ones succeed.
	if _, err := s.rooms.Visible(ctx, attachment.RoomID, user.ID); err != nil {
		return roomError(err)
	}

	// What is answered is the file's name and caption, as its message has them.
	if attachment.EventID != "" {
		if !tokenMayRead(c) {
			return mayNotRead(c)
		}
		if decision := currentPermissions(c).AllowsChannel(authz.PermChannelRead, attachment.RoomID); !decision.Allowed {
			return echo.NewHTTPError(http.StatusForbidden, decision.Error())
		}
	}

	moderator := currentPermissions(c).AllowsServer(authz.PermModerationReview).Allowed
	mine := attachment.UploaderAddress == s.rooms.UserAddress(user.Username)

	if !moderator && !mine {
		return echo.NewHTTPError(http.StatusForbidden,
			"only whoever sent this file, or a moderator, may mark it")
	}

	if request.Sensitive {
		source := attachments.SensitiveByUploader
		if moderator && !mine {
			source = attachments.SensitiveByModerator
		}

		if err := s.attachments.MarkSensitive(ctx, id,
			s.rooms.UserAddress(user.Username), source); err != nil {
			return attachmentError(err)
		}

		s.recordModeration(c, user, audit.ActionMediaMarked, "attachment", id.String(),
			map[string]any{"source": string(source)})
	} else {
		err := s.attachments.UnmarkSensitive(ctx, id, user.ID, moderator)
		if errors.Is(err, attachments.ErrMarkNotYours) {
			return echo.NewHTTPError(http.StatusForbidden,
				"a moderator marked this, so only a moderator can unmark it")
		}
		if err != nil {
			return attachmentError(err)
		}

		s.recordModeration(c, user, audit.ActionMediaUnmarked, "attachment", id.String(), nil)
	}

	updated, err := s.attachments.Get(ctx, id)
	if err != nil {
		return attachmentError(err)
	}
	s.tellOfFile(ctx, updated, realtime.FrameFileMarked, map[string]any{
		"sensitive": updated.Sensitive(), "sensitiveSource": string(updated.SensitiveSource),
	})
	return c.JSON(http.StatusOK, attachmentResponseOf(updated))
}

// coverHeader says that a preview is a cover and not the picture itself.
const coverHeader = "X-Baraza-Cover"

/*
streamObscured serves the placeholder shown in place of sensitive media.

Generated per request rather than stored. A stored one would be a second file
to keep in step with the first, to reclaim when the attachment goes, and to
regenerate whenever a mark changes — where generating it costs a decode of an
image that is already only a few kilobytes.

A failure falls back to refusing rather than to the real preview. Serving the
image because the placeholder could not be made would defeat the marking in
precisely the circumstances nobody is watching.
*/
func (s *Server) streamObscured(
	c *echo.Context,
	ctx context.Context,
	attachment *attachments.Attachment,
) error {
	reader, err := s.attachments.OpenPreview(ctx, attachment)
	if err != nil {
		return attachmentError(err)
	}
	defer reader.Close()

	answerWhenDrawn(c)
	obscured, err := attachments.GenerateObscured(ctx, reader)
	_ = http.NewResponseController(c.Response()).SetWriteDeadline(time.Now().Add(coverReadTimeout))
	if err != nil {
		// Somebody who left while it waited its turn is not a fault.
		if ctx.Err() == nil {
			s.log.Error("cannot obscure sensitive media",
				"attachment", attachment.ID, "error", err)
		}
		return echo.NewHTTPError(http.StatusUnprocessableEntity,
			"this media cannot be shown")
	}

	header := c.Response().Header()
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Security-Policy", "default-src 'none'; sandbox; frame-ancestors 'none'")
	header.Set("X-Frame-Options", "DENY")
	/*
		Not cached, unlike the preview it stands in for.

		A cached placeholder would still be served after a moderator lifted the
		mark, and — worse in the other direction — a preview cached before a
		mark was applied would keep being served after it. Sensitive media is
		the case where a stale answer is the expensive one.
	*/
	header.Set("Cache-Control", "no-store")
	// So that a client keeping previews can tell this from the picture, which is
	// answered at the same address once the mark is lifted.
	header.Set(coverHeader, "1")

	return c.Blob(http.StatusOK, "image/png", obscured)
}
