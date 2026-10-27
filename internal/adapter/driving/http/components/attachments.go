package components

import (
	"context"
	"strconv"
	"strings"

	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
)

// documentAccept lists the files the composer offers to attach.
const documentAccept = ".txt,.md,.markdown,.csv,.docx,.odt,.pdf,text/plain,text/markdown,text/csv," +
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document,application/vnd.oasis.opendocument.text,application/pdf"

// FileSize names a size as the member reads it, in French "820 o", "12 Ko"
// rounded up, "1,5 Mo". The numbers are written as strings, which the printer
// leaves ungrouped.
func FileSize(ctx context.Context, bytes int64) string {
	switch {
	case bytes < 1024:
		return t(ctx, "attachments.size.bytes", strconv.FormatInt(bytes, 10))
	case bytes < 1<<20:
		return t(ctx, "attachments.size.kilobytes", strconv.FormatInt((bytes+1023)/1024, 10))
	}
	size := strconv.FormatFloat(float64(bytes)/(1<<20), 'f', 1, 64)
	return t(ctx, "attachments.size.megabytes", strings.Replace(strings.TrimSuffix(size, ".0"), ".", t(ctx, "models.number.decimal_separator"), 1))
}

// DocumentFormatLabel names the format a document was read in.
func DocumentFormatLabel(ctx context.Context, format chatdomain.DocumentFormat) string {
	switch format {
	case chatdomain.DocumentMarkdown:
		return "Markdown"
	case chatdomain.DocumentCSV:
		return "CSV"
	case chatdomain.DocumentDOCX:
		return "Word"
	case chatdomain.DocumentODT:
		return "OpenDocument"
	case chatdomain.DocumentPDF:
		return "PDF"
	default:
		return t(ctx, "attachments.format.text")
	}
}
