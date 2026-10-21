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

// Extractor reads the text formats of the package documentation.
type Extractor struct{}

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
	extension := strings.ToLower(path.Ext(strings.ReplaceAll(upload.Name, `\`, "/")))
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
