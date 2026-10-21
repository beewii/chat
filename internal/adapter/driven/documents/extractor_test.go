package documents

import (
	"context"
	"errors"
	"testing"

	"github.com/beewii/chat/internal/core/chat/domain"
)

func TestExtractorReadsTextMarkdownAndCSV(t *testing.T) {
	for name, tt := range map[string]struct {
		upload domain.Upload
		format domain.DocumentFormat
		text   string
	}{
		"text":              {domain.Upload{Name: "notes.txt", Data: []byte("a\r\nb\rc\n")}, domain.DocumentText, "a\nb\nc\n"},
		"byte order":        {domain.Upload{Name: "notes.txt", Data: []byte("\uFEFFété")}, domain.DocumentText, "été"},
		"upper case":        {domain.Upload{Name: "LISEZ-MOI.MD", Data: []byte("# Titre")}, domain.DocumentMarkdown, "# Titre"},
		"markdown":          {domain.Upload{Name: "guide.markdown", Data: []byte("*a*")}, domain.DocumentMarkdown, "*a*"},
		"windows path":      {domain.Upload{Name: `C:\export\clients.csv`, Data: []byte("nom;ville\r\nJean;Lyon")}, domain.DocumentCSV, "nom;ville\nJean;Lyon"},
		"empty is no error": {domain.Upload{Name: "vide.txt"}, domain.DocumentText, ""},
	} {
		t.Run(name, func(t *testing.T) {
			format, text, err := Extractor{}.ExtractText(context.Background(), tt.upload)
			if err != nil || format != tt.format || text != tt.text {
				t.Fatalf("ExtractText() = %q, %q, %v", format, text, err)
			}
		})
	}
}

func TestExtractorRefusesOtherFilesAndBinaryContent(t *testing.T) {
	for name, tt := range map[string]struct {
		upload domain.Upload
		want   error
	}{
		"image":            {domain.Upload{Name: "photo.jpg", Data: []byte("x")}, domain.ErrUnsupportedDocument},
		"no extension":     {domain.Upload{Name: "txt", Data: []byte("x")}, domain.ErrUnsupportedDocument},
		"double extension": {domain.Upload{Name: "notes.txt.exe", Data: []byte("x")}, domain.ErrUnsupportedDocument},
		"office document":  {domain.Upload{Name: "lettre.docx", Data: []byte("PK\x03\x04")}, domain.ErrUnsupportedDocument},
		"latin-1":          {domain.Upload{Name: "notes.txt", Data: []byte("caf\xe9")}, domain.ErrUnreadableDocument},
		"NUL":              {domain.Upload{Name: "notes.csv", Data: []byte("a\x00b")}, domain.ErrUnreadableDocument},
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := (Extractor{}).ExtractText(context.Background(), tt.upload); !errors.Is(err, tt.want) {
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestExtractorStopsOnACancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := (Extractor{}).ExtractText(ctx, domain.Upload{Name: "a.txt", Data: []byte("x")}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v", err)
	}
}
