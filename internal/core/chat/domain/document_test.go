package domain

import (
	"strings"
	"testing"
)

func TestHistorySendsDocumentsAfterTheirMessageWithoutNames(t *testing.T) {
	turns := History([]Message{
		{Role: RoleUser, Status: StatusComplete, Content: "Résume", Documents: []Document{
			{Name: "secret-jean.txt", Format: DocumentText, Text: "Bonjour Jean"},
			{Name: "liste.csv", Format: DocumentCSV, Text: "nom\nJean"},
		}},
		{Role: RoleAssistant, Status: StatusComplete, Content: "Résumé"},
	})
	want := "Résume\n\n<document index=\"1\" format=\"txt\">\nBonjour Jean\n</document>\n\n<document index=\"2\" format=\"csv\">\nnom\nJean\n</document>"
	if len(turns) != 2 || turns[0].Content != want || turns[1].Content != "Résumé" {
		t.Fatalf("turns = %q", turns)
	}
	if strings.Contains(turns[0].Content, "secret-jean") || strings.Contains(turns[0].Content, "liste.csv") {
		t.Fatal("a document name reached the gateway")
	}
}

func TestDocumentNameKeepsASafeBaseName(t *testing.T) {
	for name, want := range map[string]string{
		"notes.txt":                       "notes.txt",
		`C:\Users\ada\rapport final.md`:   "rapport final.md",
		"../../etc/passwd":                "passwd",
		"  a\x00b\tc\u202e.csv  ":         "abc\u202e.csv",
		"bad\xffname.txt":                 "badname.txt",
		"":                                "document",
		"dossier/":                        "document",
		strings.Repeat("é", 300) + ".txt": strings.Repeat("é", 255),
	} {
		if got := DocumentName(name); got != want {
			t.Errorf("DocumentName(%q) = %q, want %q", name, got, want)
		}
	}
}
