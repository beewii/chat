package components

import (
	"strconv"
	"strings"

	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
)

// documentAccept lists the files the composer offers to attach.
const documentAccept = ".txt,.md,.markdown,.csv,.docx,.odt,.pdf,text/plain,text/markdown,text/csv," +
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document,application/vnd.oasis.opendocument.text,application/pdf"

// FileSize names a size as the member reads it: "820 o", "12 Ko" rounded up,
// "1,5 Mo".
func FileSize(bytes int64) string {
	switch {
	case bytes < 1024:
		return strconv.FormatInt(bytes, 10) + " o"
	case bytes < 1<<20:
		return strconv.FormatInt((bytes+1023)/1024, 10) + " Ko"
	}
	size := strconv.FormatFloat(float64(bytes)/(1<<20), 'f', 1, 64)
	return strings.Replace(strings.TrimSuffix(size, ".0"), ".", ",", 1) + " Mo"
}

// DocumentFormatLabel names the format a document was read in.
func DocumentFormatLabel(format chatdomain.DocumentFormat) string {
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
		return "Texte"
	}
}
