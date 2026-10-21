package documents

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
		"fake PDF":         {domain.Upload{Name: "lettre.pdf", Data: []byte("texte")}, domain.ErrUnreadableDocument},
		"fake DOCX":        {domain.Upload{Name: "lettre.docx", Data: []byte("texte")}, domain.ErrUnreadableDocument},
		"broken archive":   {domain.Upload{Name: "lettre.docx", Data: []byte("PK\x03\x04")}, domain.ErrUnreadableDocument},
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

// The fixtures were written by LibreOffice from the same three lines of
// text; scan.pdf is an image of a name, mixed.pdf the text then that image,
// and protected.pdf the text under a user password.
const fixtureText = "Compte rendu\nJean Dupont a rencontré Marie Curie à Lyon.\nÉcrivez à jean.dupont@example.fr."

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// isolate gives the test its own temporary and home directories, to check
// that reading leaves nothing behind.
func isolate(t *testing.T) (temporary, home string) {
	temporary, home = t.TempDir(), t.TempDir()
	t.Setenv("TMPDIR", temporary)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	return temporary, home
}

func assertEmptyDir(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("%s holds %v, %v; want nothing left", dir, entries, err)
	}
}

func TestExtractorReadsDOCXODTAndPDFBySignature(t *testing.T) {
	temporary, home := isolate(t)
	tests := []struct {
		name, fixture string
		format        domain.DocumentFormat
		want          string
	}{
		{name: "lettre.docx", fixture: "lettre.docx", format: domain.DocumentDOCX, want: fixtureText},
		{name: "lettre.odt", fixture: "lettre.odt", format: domain.DocumentODT, want: fixtureText},
		{name: "lettre.pdf", fixture: "lettre.pdf", format: domain.DocumentPDF, want: fixtureText},
		{name: "renommé.txt", fixture: "lettre.pdf", format: domain.DocumentPDF, want: fixtureText},
		{name: "sans-extension", fixture: "lettre.docx", format: domain.DocumentDOCX, want: fixtureText},
		{name: "mixed.pdf", fixture: "mixed.pdf", format: domain.DocumentPDF, want: fixtureText + "\n[Page 2 : image non lue]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			format, text, err := Extractor{}.ExtractText(context.Background(), domain.Upload{Name: tt.name, Data: fixture(t, tt.fixture)})
			if err != nil || format != tt.format || text != tt.want {
				t.Fatalf("ExtractText() = %q, %q, %v, want %q, %q", format, text, err, tt.format, tt.want)
			}
		})
	}
	assertEmptyDir(t, temporary)
	assertEmptyDir(t, home)
}

func TestExtractorRefusesScannedProtectedAndDamagedDocuments(t *testing.T) {
	temporary, _ := isolate(t)
	pdf := fixture(t, "lettre.pdf")
	tests := []struct {
		name string
		data []byte
		want error
	}{
		{name: "scan.pdf", data: fixture(t, "scan.pdf"), want: domain.ErrScannedDocument},
		{name: "protected.pdf", data: fixture(t, "protected.pdf"), want: domain.ErrUnreadableDocument},
		{name: "truncated.pdf", data: pdf[:len(pdf)/2], want: domain.ErrUnreadableDocument},
		{name: "truncated.docx", data: fixture(t, "lettre.docx")[:2000], want: domain.ErrUnreadableDocument},
		{name: "tableur.ods", data: archive(t, map[string][]byte{"mimetype": []byte("application/vnd.oasis.opendocument.spreadsheet"), "content.xml": nil}), want: domain.ErrUnsupportedDocument},
		{name: "archive.zip", data: archive(t, map[string][]byte{"notes.txt": []byte("x")}), want: domain.ErrUnsupportedDocument},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, _, err := (Extractor{}).ExtractText(context.Background(), domain.Upload{Name: tt.name, Data: tt.data}); !errors.Is(err, tt.want) {
				t.Fatalf("ExtractText() error = %v, want %v", err, tt.want)
			}
		})
	}
	assertEmptyDir(t, temporary)
}

func TestExtractorRefusesArchivesThatExpandTooMuch(t *testing.T) {
	isolate(t)
	bomb := archive(t, map[string][]byte{"word/document.xml": []byte("<w:document/>"), "word/media/zeros.bin": make([]byte, maxUncompressedBytes)})
	if len(bomb) > 1<<20 {
		t.Fatalf("bomb is %d bytes, want a small archive that expands to 64 MiB", len(bomb))
	}
	crowded := map[string][]byte{"word/document.xml": nil}
	for i := range maxArchiveEntries {
		crowded[fmt.Sprintf("word/media/%d.bin", i)] = nil
	}
	for name, data := range map[string][]byte{"bomb.docx": bomb, "crowded.docx": archive(t, crowded)} {
		if _, _, err := (Extractor{}).ExtractText(context.Background(), domain.Upload{Name: name, Data: data}); !errors.Is(err, domain.ErrUnreadableDocument) {
			t.Fatalf("%s error = %v, want ErrUnreadableDocument", name, err)
		}
	}
}

func archive(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for name, data := range files {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestPrintableDropsControlCharactersOrRefusesGlyphCodes(t *testing.T) {
	if text, err := printable("Compte rendu de la réunion\x07 avec Jean\r\n\tDupont à Lyon\xff"); err != nil || text != "Compte rendu de la réunion avec Jean\n\tDupont à Lyon" {
		t.Fatalf("printable() = %q, %v", text, err)
	}
	// What a PDF font without a Unicode map yields: two-byte glyph codes.
	if _, err := printable("\x00$\x00%\x00&\x00'\x00( \x00)"); !errors.Is(err, domain.ErrUnreadableDocument) {
		t.Fatalf("printable() of glyph codes error = %v, want ErrUnreadableDocument", err)
	}
}
