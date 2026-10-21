package documents

import (
	"bytes"
	"context"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/beewii/chat/internal/core/chat/domain"
	"github.com/beewii/chat/internal/core/chat/port/driven"
)

var _ driven.TextExtractor = Extractor{}

// Extractor reads the formats of the package documentation.
type Extractor struct{}

// signedExtensions name the formats told apart by their signature: a file
// that claims one without it is damaged.
var signedExtensions = map[string]bool{".docx": true, ".odt": true, ".pdf": true}

var textFormats = map[string]domain.DocumentFormat{
	".txt":      domain.DocumentText,
	".md":       domain.DocumentMarkdown,
	".markdown": domain.DocumentMarkdown,
	".csv":      domain.DocumentCSV,
}

var (
	byteOrderMark = []byte("\uFEFF")
	lineEndings   = strings.NewReplacer("\r\n", "\n", "\r", "\n")
)

func (Extractor) ExtractText(ctx context.Context, upload domain.Upload) (domain.DocumentFormat, string, error) {
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	switch {
	case bytes.HasPrefix(upload.Data, []byte("%PDF-")):
		text, err := readDocument(upload.Data, domain.DocumentPDF)
		return domain.DocumentPDF, text, err
	case bytes.HasPrefix(upload.Data, []byte("PK\x03\x04")):
		format, err := archiveFormat(upload.Data)
		if err != nil {
			return "", "", err
		}
		text, err := readDocument(upload.Data, format)
		return format, text, err
	}
	extension := strings.ToLower(path.Ext(strings.ReplaceAll(upload.Name, `\`, "/")))
	if signedExtensions[extension] {
		return "", "", domain.ErrUnreadableDocument
	}
	format, ok := textFormats[extension]
	if !ok {
		return "", "", domain.ErrUnsupportedDocument
	}
	data := bytes.TrimPrefix(upload.Data, byteOrderMark)
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return "", "", domain.ErrUnreadableDocument
	}
	return format, lineEndings.Replace(string(data)), nil
}
