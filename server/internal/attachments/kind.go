package attachments

import (
	"slices"
	"strings"
)

// Group is the heading a file is listed under when a conversation's files are
// browsed by type.
type Group string

const (
	GroupPhotos    Group = "photos"
	GroupVideos    Group = "videos"
	GroupAudio     Group = "audio"
	GroupDocuments Group = "documents"
	GroupOther     Group = "other"
)

// GroupOf says which group a kind belongs to.
//
// Taken from the kind rather than from the type again, so the list of files
// and the message that shows one can never disagree about what it is.
func GroupOf(kind string) Group {
	switch kind {
	case "image":
		return GroupPhotos
	case "video":
		return GroupVideos
	case "audio":
		return GroupAudio
	case "pdf", "document", "markdown", "text", "code":
		return GroupDocuments
	default:
		return GroupOther
	}
}

// Groups are the types a list of files can be narrowed to.
var Groups = []Group{GroupPhotos, GroupVideos, GroupAudio, GroupDocuments, GroupOther}

// fileRule recognises files by content type or by how the name ends.
//
// Data rather than code, because the list of files is filtered by type in the
// database: the query is given these same lists, so what a message calls a file
// and what the list files it under are decided from one place.
type fileRule struct {
	// types are whole content types, prefixes how one may begin, and endings
	// how a name may end, all in lower case.
	types, prefixes, endings []string
}

var (
	// Served as an opaque download, so it is a file rather than an image.
	inertImages = fileRule{types: []string{"image/svg+xml"}}
	images      = fileRule{prefixes: []string{"image/"}}
	videos      = fileRule{prefixes: []string{"video/"}}
	audio       = fileRule{prefixes: []string{"audio/"}}
	pdfs        = fileRule{types: []string{"application/pdf"}}
	texts       = fileRule{types: textualTypes}

	// archives are the container formats people actually send.
	//
	// By extension as well as by type, because a zip and every format built on
	// one share a signature: an office document, a jar and an epub are all zip
	// files, and the type alone cannot separate them.
	archives = fileRule{
		types: []string{
			"application/zip", "application/x-zip-compressed",
			"application/x-tar", "application/gzip", "application/x-gzip",
			"application/x-bzip2", "application/x-7z-compressed",
			"application/vnd.rar", "application/x-rar-compressed",
			"application/x-xz", "application/zstd",
		},
		endings: []string{".zip", ".tar", ".gz", ".tgz", ".bz2", ".7z", ".rar", ".xz", ".zst"},
	}

	// documents are the formats an office suite produces.
	documents = fileRule{
		types: []string{
			"application/msword",
			"application/vnd.ms-excel",
			"application/vnd.ms-powerpoint",
			"application/vnd.oasis.opendocument.text",
			"application/vnd.oasis.opendocument.spreadsheet",
			"application/vnd.oasis.opendocument.presentation",
			"application/rtf", "application/epub+zip",
		},
		prefixes: []string{"application/vnd.openxmlformats-officedocument."},
		endings: []string{
			".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx",
			".odt", ".ods", ".odp", ".rtf", ".epub",
		},
	}
)

func (r fileRule) matches(contentType, filename string) bool {
	return slices.Contains(r.types, contentType) ||
		slices.ContainsFunc(r.prefixes, func(prefix string) bool {
			return strings.HasPrefix(contentType, prefix)
		}) ||
		hasSuffix(filename, r.endings...)
}

/*
Kind says how to present a file.

Every attachment gets a kind, including ones that can only be downloaded.
Returning "" for everything unrecognised meant a client could not tell a
spreadsheet from an unknown blob, so an archive, a document and a stray binary
all drew the same generic box with the same generic icon.

Decided here rather than in each client, so every client makes the same choice
— and so markdown, which has no magic bytes and is detected as plain text, is
recognised once rather than guessed from a filename in three places.

The order matters, and ListFiles asks in the same one: a test runs a table of
files through both.
*/
func Kind(contentType, filename string) string {
	contentType = strings.ToLower(contentType)

	switch {
	case inertImages.matches(contentType, filename):
		return "file"
	case images.matches(contentType, filename):
		return "image"
	case videos.matches(contentType, filename):
		return "video"
	case audio.matches(contentType, filename):
		return "audio"
	case pdfs.matches(contentType, filename):
		return "pdf"
	case texts.matches(contentType, filename):
		if IsMarkdown(contentType, filename) {
			return "markdown"
		}
		if isCode(filename) {
			return "code"
		}
		return "text"
	case archives.matches(contentType, filename):
		return "archive"
	case documents.matches(contentType, filename):
		return "document"
	default:
		// Never empty: a client showing a download needs to know it is showing
		// one, and "file" is a truthful answer where the others are guesses.
		return "file"
	}
}

// isCode marks a text file a client should show with a monospaced face.
//
// By extension only: source code is plain text to any content sniffer, and the
// name is the only thing that says which language it is.
func isCode(filename string) bool {
	return hasSuffix(filename,
		".go", ".ts", ".tsx", ".js", ".jsx", ".vue", ".py", ".rb", ".rs",
		".java", ".kt", ".swift", ".c", ".h", ".cpp", ".hpp", ".cs", ".php",
		".sh", ".bash", ".zsh", ".sql", ".yaml", ".yml", ".toml", ".json",
		".xml", ".html", ".css", ".scss", ".ini", ".conf", ".dockerfile")
}

func hasSuffix(filename string, suffixes ...string) bool {
	lowered := strings.ToLower(filename)
	for _, suffix := range suffixes {
		if strings.HasSuffix(lowered, suffix) {
			return true
		}
	}
	return false
}
