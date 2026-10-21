package documents

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"unicode"

	"github.com/bornholm/go-anon/pkg/docprocessor"
	anondocx "github.com/bornholm/go-anon/pkg/docx"
	anonodt "github.com/bornholm/go-anon/pkg/odt"
	anonpdf "github.com/bornholm/go-anon/pkg/pdf"
	pdfapi "github.com/pdfcpu/pdfcpu/pkg/api"

	"github.com/beewii/chat/internal/core/chat/domain"
)

// Archive limits: a DOCX or ODT whose entries would expand beyond them is
// refused before it is read. archive/zip refuses an entry that expands beyond
// its declared size, so the declared sizes bound the reading.
const (
	maxArchiveEntries    = 10000
	maxUncompressedBytes = 64 << 20
)

const odtMimeType = "application/vnd.oasis.opendocument.text"

var walkers = map[domain.DocumentFormat]func(string) (docprocessor.Walker, error){
	domain.DocumentDOCX: anondocx.NewWalkerFromFile,
	domain.DocumentODT:  anonodt.NewWalkerFromFile,
	domain.DocumentPDF:  anonpdf.NewWalkerFromFile,
}

// pdfcpu otherwise writes its configuration under the home directory.
var disablePDFConfigDir = sync.OnceFunc(pdfapi.DisableConfigDir)

// archiveFormat tells a DOCX from an ODT text document by their entries.
func archiveFormat(data []byte) (domain.DocumentFormat, error) {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(archive.File) > maxArchiveEntries {
		return "", domain.ErrUnreadableDocument
	}
	var format domain.DocumentFormat
	var total uint64
	for _, file := range archive.File {
		if file.UncompressedSize64 > maxUncompressedBytes-total {
			return "", domain.ErrUnreadableDocument
		}
		total += file.UncompressedSize64
		switch {
		case file.Name == "word/document.xml":
			format = domain.DocumentDOCX
		case file.Name == "mimetype" && isODT(file):
			format = domain.DocumentODT
		}
	}
	if format == "" {
		return "", domain.ErrUnsupportedDocument
	}
	return format, nil
}

func isODT(file *zip.File) bool {
	reader, err := file.Open()
	if err != nil {
		return false
	}
	defer reader.Close()
	mimeType, err := io.ReadAll(io.LimitReader(reader, int64(len(odtMimeType))+1))
	return err == nil && strings.TrimSpace(string(mimeType)) == odtMimeType
}

// readDocument reads the text of a DOCX, ODT or PDF document with the go-anon
// walkers, one segment per line. They read a file: data goes to a temporary
// file only its owner can read, removed before returning. A parser panic or
// error makes the document unreadable. A PDF whose pages are all images is a
// scanned document; an image page of a PDF with text is marked.
func readDocument(data []byte, format domain.DocumentFormat) (text string, err error) {
	disablePDFConfigDir()
	file, err := os.CreateTemp("", "chat-document-*."+string(format))
	if err != nil {
		return "", fmt.Errorf("create temporary document: %w", err)
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if err = errors.Join(err, file.Close()); err != nil {
		return "", fmt.Errorf("write temporary document: %w", err)
	}

	defer func() {
		if recovered := recover(); recovered != nil {
			text, err = "", fmt.Errorf("%w: parser panic: %v", domain.ErrUnreadableDocument, recovered)
		}
	}()
	walker, err := walkers[format](file.Name())
	if err != nil {
		return "", fmt.Errorf("%w: %w", domain.ErrUnreadableDocument, err)
	}
	var lines []string
	if err := walker.Walk(func(segment docprocessor.Segment) error {
		lines = append(lines, segment.Text)
		return nil
	}); err != nil {
		return "", fmt.Errorf("%w: %w", domain.ErrUnreadableDocument, err)
	}
	if pdf, ok := walker.(*anonpdf.Walker); ok {
		images := pdf.RasterPages()
		if len(lines) == 0 && len(images) > 0 {
			return "", domain.ErrScannedDocument
		}
		for _, page := range images {
			lines = append(lines, fmt.Sprintf("[Page %d : image non lue]", page))
		}
	}
	return printable(strings.Join(lines, "\n"))
}

// printable drops the control characters a walker can return in place of
// text: a PDF font without a Unicode map gives raw glyph codes, NUL included,
// which no database text column accepts. A text made of them in more than one
// character out of twenty is unreadable rather than cleaned up.
func printable(text string) (string, error) {
	text = strings.ToValidUTF8(text, "")
	var kept strings.Builder
	controls, total := 0, 0
	for _, r := range text {
		total++
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			controls++
			continue
		}
		kept.WriteRune(r)
	}
	if controls*20 > total {
		return "", fmt.Errorf("%w: %d control characters out of %d", domain.ErrUnreadableDocument, controls, total)
	}
	return kept.String(), nil
}
