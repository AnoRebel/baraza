package attachments

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/AnoRebel/baraza/server/internal/db"
	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
)

const (
	// MaxListed is the most files one page of a list holds.
	MaxListed = 100
	// defaultListed is what a page holds when the reader does not say.
	defaultListed = 50
)

// ErrBadCursor is returned for a place in a list that this server did not give.
var ErrBadCursor = errors.New("attachments: not a place in a list of files")

// Listing asks for a page of files.
type Listing struct {
	// RoomID and UploaderID are the scope; neither means everything.
	RoomID, UploaderID *uuid.UUID
	// UploaderAddress is the scope for an uploader without an account here.
	UploaderAddress string
	ReaderID        uuid.UUID
	// FileID asks for that file alone, on the terms the rest is listed on.
	FileID *uuid.UUID
	// HideBlocked leaves out files on messages from people the reader has
	// blocked, and those in threads such people started.
	HideBlocked bool
	// Panel leaves out files not on a readable message, and those on messages
	// whose timer starts when read.
	Panel bool
	// Stored leaves out files that take no space here, being on another server
	// until somebody opens them.
	Stored bool
	Group  Group  // empty for all
	BySize bool   // largest first; otherwise newest first
	After  string // the cursor from the previous page
	Limit  int32  // 1 to MaxListed, 50 when unset
}

// The states a listed file can be in.
const (
	FileSent = "sent"
	// FileUnsent was uploaded and is on no message, nor waiting for one.
	FileUnsent = "unsent"
	// FileScheduled is held by a message its uploader has still to send.
	FileScheduled = "scheduled"
	// FileDisappearing is on a message whose timer starts when it is read, so
	// neither its name nor its content may be shown outside that message. It
	// may also be an event's cover, which this says before.
	FileDisappearing = "disappearing"
	// FileCover is an event's cover, whether or not it was also sent.
	FileCover = "cover"
)

// Listed is a file in a list, and where it stands.
type Listed struct {
	Attachment
	// EventID is the message the file is on, and ThreadRoot the message whose
	// thread that is in. Each is empty where there is none.
	EventID, ThreadRoot string
	// State is one of the constants above. A file whose message has been
	// deleted, but which has not been removed yet, is still FileSent.
	State string
	// InUse says that an event or a scheduled message needs the file, whatever
	// its state: it cannot be deleted until that is changed.
	InUse bool
	// Seen says that the reader has seen the message it is on, or sent it.
	Seen bool
	// Copies is how many of the uploader's files share its bytes, this one
	// included: above one, deleting it frees no space.
	Copies int64
}

/*
List reads a page of files, and the cursor for the next one, which is empty at
the end.

What may be listed is decided here for every caller; who may ask is not. The
caller has checked that the reader belongs to the conversation, or is asking
about their own files, or may administer everybody's.
*/
func (s *Service) List(ctx context.Context, ask Listing) (files []Listed, next string, err error) {
	limit := ask.Limit
	if limit <= 0 {
		limit = defaultListed
	}
	limit = min(limit, MaxListed)

	params := dbgen.ListFilesParams{
		RoomID: ask.RoomID, UploaderID: ask.UploaderID, UploaderAddress: ask.UploaderAddress, FileID: ask.FileID,
		ReaderID: ask.ReaderID, HideBlocked: ask.HideBlocked, Panel: ask.Panel, Stored: ask.Stored,
		BySize: ask.BySize,
		// One more than asked, which is how a page learns there is another.
		MaxRows: limit + 1,

		FileGroup:       string(ask.Group),
		InertImageTypes: inertImages.typePatterns(),
		PhotoTypes:      images.typePatterns(),
		VideoTypes:      videos.typePatterns(),
		AudioTypes:      audio.typePatterns(),
		TextTypes:       append(pdfs.typePatterns(), texts.typePatterns()...),
		ArchiveTypes:    archives.typePatterns(),
		ArchiveNames:    archives.namePatterns(),
		DocumentTypes:   documents.typePatterns(),
		DocumentNames:   documents.namePatterns(),
	}
	if ask.After != "" {
		value, id, err := parseCursor(ask.After, ask.BySize)
		if err != nil {
			return nil, "", err
		}
		params.AfterID = &id
		if ask.BySize {
			params.AfterSize = value
		} else {
			params.AfterTime = time.UnixMicro(value)
			// Past what the database can hold, so not a moment it gave.
			if params.AfterTime.Year() > 9999 {
				return nil, "", ErrBadCursor
			}
		}
	}

	rows, err := dbgen.New(plannedEachTime{s.pool}).ListFiles(ctx, params)
	if err != nil {
		return nil, "", fmt.Errorf("attachments: listing files: %w", err)
	}
	if len(rows) > int(limit) {
		last, following := rows[limit-1].Attachment, rows[limit].Attachment
		rows = rows[:limit]
		value := last.CreatedAt.UnixMicro()
		if ask.BySize {
			value = last.SizeBytes
		}
		next = formatCursor(value, between(following.ID, last.ID), ask.BySize)
	}

	files = make([]Listed, 0, len(rows))
	for _, row := range rows {
		file := Listed{Attachment: *fromRow(row.Attachment), State: row.State, InUse: row.InUse, Seen: row.Seen, Copies: row.Copies}
		file.EventID = file.Attachment.EventID
		if row.ThreadRootID != nil {
			file.ThreadRoot = *row.ThreadRootID
		}
		files = append(files, file)
	}
	return files, next, nil
}

/*
between is an identifier after one file's and up to that of the file listed
before it, which divides the two if they share a size or a moment. It is neither
of theirs beyond what tells them apart, for a caller that may not say what file
a page ends with.
*/
func between(following, last uuid.UUID) uuid.UUID {
	var place uuid.UUID
	for i := range last {
		place[i] = last[i]
		if last[i] != following[i] {
			break
		}
	}
	return place
}

/*
plannedEachTime runs queries without keeping them prepared.

ListFiles answers for every scope, order and type, and finds the right index
only when it is planned knowing which was asked for. Postgres gives a statement
kept prepared one plan for all of them after a few runs, and that one reads
every file there is.
*/
type plannedEachTime struct{ *db.Pool }

func (p plannedEachTime) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	return p.Pool.Query(ctx, sql, append([]any{pgx.QueryExecModeCacheDescribe}, args...)...)
}

// A cursor is where a page ended: the order it was in, what it was sorted by,
// in microseconds or bytes, and an identifier, which orders files that share
// it. The order is there because a moment read as a size, or a size as a
// moment, is a place too, only the wrong one.
func formatCursor(value int64, id uuid.UUID, bySize bool) string {
	return base64.RawURLEncoding.EncodeToString(
		[]byte(cursorOrder(bySize) + strconv.FormatInt(value, 10) + " " + id.String()))
}

func cursorOrder(bySize bool) string {
	if bySize {
		return "size "
	}
	return "date "
}

func parseCursor(cursor string, bySize bool) (int64, uuid.UUID, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return 0, uuid.UUID{}, ErrBadCursor
	}
	place, ours := strings.CutPrefix(string(raw), cursorOrder(bySize))
	if !ours {
		return 0, uuid.UUID{}, ErrBadCursor
	}
	number, identifier, _ := strings.Cut(place, " ")
	value, err := strconv.ParseInt(number, 10, 64)
	if err != nil || value < 0 {
		return 0, uuid.UUID{}, ErrBadCursor
	}
	id, err := uuid.Parse(identifier)
	if err != nil {
		return 0, uuid.UUID{}, ErrBadCursor
	}
	return value, id, nil
}

// typePatterns and namePatterns are a rule as LIKE patterns, which is how the
// database asks what matches asks.
func (r fileRule) typePatterns() []string {
	patterns := make([]string, 0, len(r.types)+len(r.prefixes))
	for _, whole := range r.types {
		patterns = append(patterns, literalPattern.Replace(whole))
	}
	for _, prefix := range r.prefixes {
		patterns = append(patterns, literalPattern.Replace(prefix)+"%")
	}
	return patterns
}

func (r fileRule) namePatterns() []string {
	patterns := make([]string, 0, len(r.endings))
	for _, ending := range r.endings {
		patterns = append(patterns, "%"+literalPattern.Replace(ending))
	}
	return patterns
}

// literalPattern keeps what LIKE would read as a wildcard as itself.
var literalPattern = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
