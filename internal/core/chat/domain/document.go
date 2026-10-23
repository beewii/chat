package domain

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxDocuments bounds the documents attached to one message.
const MaxDocuments = 5

const maxDocumentNameRunes = 255

var (
	ErrTooManyDocuments = fmt.Errorf("a chat message takes at most %d documents", MaxDocuments)
	// ErrUnsupportedDocument, ErrUnreadableDocument and ErrScannedDocument
	// come from the text extractor; ErrEmptyDocument and ErrDocumentTooLarge
	// from the text it read. Each reaches callers wrapped in a DocumentError.
	ErrUnsupportedDocument = errors.New("document format is not supported")
	ErrUnreadableDocument  = errors.New("document text cannot be read")
	ErrScannedDocument     = errors.New("document is a scan without text")
	ErrEmptyDocument       = errors.New("document has no text")
	ErrDocumentTooLarge    = errors.New("document text is too large")
)

// DocumentError names the attached document a message was refused for.
type DocumentError struct {
	Name string
	Err  error
}

func (e *DocumentError) Error() string { return fmt.Sprintf("document %q: %v", e.Name, e.Err) }

func (e *DocumentError) Unwrap() error { return e.Err }

// DocumentFormat is how the text of a document was read.
type DocumentFormat string

const (
	DocumentText     DocumentFormat = "txt"
	DocumentMarkdown DocumentFormat = "markdown"
	DocumentCSV      DocumentFormat = "csv"
	DocumentDOCX     DocumentFormat = "docx"
	DocumentODT      DocumentFormat = "odt"
	DocumentPDF      DocumentFormat = "pdf"
)

// Upload is a document as the member attached it. It is read once and never
// stored.
type Upload struct {
	Name string
	Data []byte
}

// Document is what is kept of an upload: its name, format and size, shown to
// the member, and the text read from it, which the model receives.
type Document struct {
	Name      string
	Format    DocumentFormat
	SizeBytes int64
	Text      string
	// Preview is the pseudonymized text of a document of a held message,
	// empty once the message is sent.
	Preview string
}

// DocumentName is the name shown for an upload: its base name, valid UTF-8
// without control characters, of at most 255 characters, or "document".
func DocumentName(name string) string {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(name, "")))
	if utf8.RuneCountInString(name) > maxDocumentNameRunes {
		name = strings.TrimSpace(string([]rune(name)[:maxDocumentNameRunes]))
	}
	if name == "" {
		return "document"
	}
	return name
}

// documentBlock is a document as the model reads it after its message: its
// position and format, never its name, which may itself be personal data.
func documentBlock(index int, document Document) string {
	return `<document index="` + strconv.Itoa(index) + `" format="` + string(document.Format) + `">` + "\n" + document.Text + "\n</document>"
}
