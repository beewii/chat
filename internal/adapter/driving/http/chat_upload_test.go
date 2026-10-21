package httpadapter

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// testAttachmentBytes bounds the files of one message in the chat fixture.
const testAttachmentBytes = 64 << 10

type testFile struct {
	name string
	data string
}

// postMultipart posts a composer form with its files, as a browser does.
func (f chatFixture) postMultipart(t *testing.T, path string, fields map[string]string, files ...testFile) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for name, value := range fields {
		if err := writer.WriteField(name, value); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range files {
		part, err := writer.CreateFormFile("documents", file.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write([]byte(file.data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "http://demo.localhost"+path, &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.AddCookie(session())
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

func TestComposerSendsAttachedDocuments(t *testing.T) {
	f := newChatFixture(t)
	csv := "nom;ville\r\n" + strings.Repeat("Jean;Lyon\r\n", 100)
	rec := f.postMultipart(t, "/o/main/chat", map[string]string{"model": "acme/small", "message": "Résume"},
		testFile{name: "secret-clients.csv", data: csv},
		// An empty file input sends a part without a file name.
		testFile{name: "", data: ""},
	)
	path := sentLocation(t, rec)
	f.settle(t, path)
	if request := f.xolo.lastRequest(); !strings.Contains(request, `\u003cdocument index=\"1\" format=\"csv\"\u003e\nnom;ville\nJean;Lyon`) || strings.Contains(request, "secret-clients") {
		t.Fatalf("gateway request = %s", request)
	}

	rec = f.postMultipart(t, path+"/messages", map[string]string{"message": "Et ces notes ?"}, testFile{name: `C:\Notes\à lire.md`, data: "# Notes"})
	if sentLocation(t, rec) != path {
		t.Fatalf("send location = %q", rec.Header().Get("Location"))
	}
	f.settle(t, path)

	full, fragment := pageBodies(t, f.handler, path)
	for _, body := range []string{full, fragment} {
		assertContains(t, body, `aria-label="Documents joints"`, "secret-clients.csv", "CSV · 2 Ko", "à lire.md", "Markdown · 7 o")
		refuteContains(t, body, "Jean;Lyon", "# Notes")
	}
	export := pageRequest(t, f.handler, path+"/export", false).Body.String()
	assertContains(t, export, "> Documents joints : secret-clients.csv", "> Documents joints : à lire.md")
}

func TestComposerRefusesDocumentsAndKeepsTheDraft(t *testing.T) {
	six := make([]testFile, 6)
	for i := range six {
		six[i] = testFile{name: fmt.Sprintf("%d.txt", i), data: "x"}
	}
	for name, tt := range map[string]struct {
		files  []testFile
		status int
		want   string
	}{
		"over the total": {[]testFile{{name: "a.txt", data: strings.Repeat("a", 40<<10)}, {name: "b.txt", data: strings.Repeat("b", 40<<10)}}, http.StatusRequestEntityTooLarge, "Les documents joints dépassent 64 Ko au total."},
		"too many":       {six, http.StatusUnprocessableEntity, "Vous pouvez joindre 5 documents au plus."},
		"unsupported":    {[]testFile{{name: "photo.jpg", data: "x"}}, http.StatusUnprocessableEntity, "Le document « photo.jpg » n&#39;est pas pris en charge : joignez un fichier texte, Markdown, CSV, Word, OpenDocument ou PDF."},
		"unreadable":     {[]testFile{{name: "latin.txt", data: "caf\xe9"}}, http.StatusUnprocessableEntity, "Le document « latin.txt » n&#39;a pas pu être lu : il est peut-être endommagé, protégé par un mot de passe ou enregistré dans un autre encodage que UTF-8."},
		"empty":          {[]testFile{{name: "vide.txt", data: " \n "}}, http.StatusUnprocessableEntity, "Le document « vide.txt » est vide."},
		"text too long":  {[]testFile{{name: "long.txt", data: strings.Repeat("a", 4097)}}, http.StatusUnprocessableEntity, "Le texte du document « long.txt » est trop long."},
	} {
		t.Run(name, func(t *testing.T) {
			f := newChatFixture(t)
			path := f.start(t, "Bonjour")
			for _, route := range []string{"/o/main/chat", path + "/messages"} {
				rec := f.postMultipart(t, route, map[string]string{"model": "acme/small", "message": "Brouillon <b>gardé</b>"}, tt.files...)
				body := rec.Body.String()
				if rec.Code != tt.status {
					t.Fatalf("%s status=%d, want %d", route, rec.Code, tt.status)
				}
				assertContains(t, body, tt.want, ">Brouillon &lt;b&gt;gardé&lt;/b&gt;</textarea>", "Joignez de nouveau vos documents : "+tt.files[0].name)
				refuteContains(t, body, "<b>gardé</b>")
			}
			f.store.mu.Lock()
			defer f.store.mu.Unlock()
			if len(f.store.conversations) != 1 || len(f.store.conversations[0].messages) != 2 {
				t.Fatal("a refused document stored a message")
			}
		})
	}
}

// Only the multipart posts of the two composer routes may send more than
// the usual request body.
func TestOnlyComposerRoutesAcceptLargeBodies(t *testing.T) {
	f := newChatFixture(t)
	path := f.start(t, "Bonjour")
	large := strings.Repeat("a", maxRequestBody+1)
	if rec := f.postMultipart(t, path+"/title", map[string]string{"title": large}); rec.Code < http.StatusBadRequest || f.store.title(conversationIDOf(path)) != "Bonjour" {
		t.Fatalf("large multipart title status=%d", rec.Code)
	}
	if rec := f.post(t, path+"/messages", url.Values{"message": {large}}); rec.Code != http.StatusBadRequest {
		t.Fatalf("large urlencoded message status=%d", rec.Code)
	}
	// Past the files of one message and the usual body, the read stops.
	rec := f.postMultipart(t, path+"/messages", map[string]string{"message": "x"}, testFile{name: "a.txt", data: strings.Repeat("a", testAttachmentBytes+maxRequestBody)})
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("body over the limit status=%d", rec.Code)
	}
}

func TestComposerOffersToAttachDocuments(t *testing.T) {
	f := newChatFixture(t)
	path := f.start(t, "Bonjour")
	for _, page := range []string{"/o/main/chat", path} {
		full, fragment := pageBodies(t, f.handler, page)
		for _, body := range []string{full, fragment} {
			assertContains(t, body, `enctype="multipart/form-data"`, `for="composer-documents"`, `name="documents" multiple accept=".txt,.md,.markdown,.csv,.docx,.odt,.pdf,text/plain,text/markdown,text/csv,application/vnd.openxmlformats-officedocument.wordprocessingml.document,application/vnd.oasis.opendocument.text,application/pdf"`,
				"Joindre des documents", "Texte, Markdown, CSV, Word, OpenDocument et PDF, 64 Ko au total, 5 documents au plus.", "<template data-attachment-chip>", `aria-label="Documents à joindre"`)
			refuteContains(t, body, "data-reattach")
		}
	}
	// A disabled composer takes no file.
	f.xolo.update(func(x *fakeXolo) { x.models = `{"data":[]}` })
	if body := pageRequest(t, f.handler, path, false).Body.String(); !regexp.MustCompile(`<input type="file"[^>]*\sdisabled`).MatchString(body) {
		t.Fatal("the file input of a disabled composer takes files")
	}
}

// A multipart Stop, as from a page served before Stop sent its fields
// alone, still gives back its draft.
func TestMultipartStopKeepsTheDraft(t *testing.T) {
	f := newChatFixture(t)
	path := f.start(t, "Bonjour")
	f.store.mu.Lock()
	replyID := f.store.conversations[0].messages[1].ID
	f.store.mu.Unlock()
	rec := f.postMultipart(t, fmt.Sprintf("%s/replies/%d/stop", path, replyID), map[string]string{"message": "Brouillon gardé"}, testFile{name: "a.txt", data: "x"})
	if rec.Code != http.StatusOK {
		t.Fatalf("stop status=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	assertContains(t, rec.Body.String(), ">Brouillon gardé</textarea>")
}

func officeFixture(t *testing.T, name string) testFile {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "driven", "documents", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return testFile{name: name, data: string(data)}
}

func TestComposerReadsOfficeDocumentsAndRefusesScans(t *testing.T) {
	f := newChatFixture(t)
	rec := f.postMultipart(t, "/o/main/chat", map[string]string{"model": "acme/small", "message": "Résume"},
		officeFixture(t, "lettre.docx"), officeFixture(t, "lettre.odt"), officeFixture(t, "lettre.pdf"))
	path := sentLocation(t, rec)
	f.settle(t, path)
	request := f.xolo.lastRequest()
	for _, want := range []string{`format=\"docx\"`, `format=\"odt\"`, `format=\"pdf\"`, "Jean Dupont a rencontré Marie Curie à Lyon."} {
		if !strings.Contains(request, want) {
			t.Errorf("gateway request misses %s: %s", want, request)
		}
	}
	assertContains(t, pageRequest(t, f.handler, path, false).Body.String(), "Word · 5 Ko", "OpenDocument · 10 Ko", "PDF · 15 Ko")

	rec = f.postMultipart(t, path+"/messages", map[string]string{"message": "Et celui-ci ?"}, officeFixture(t, "scan.pdf"))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("scanned PDF status=%d", rec.Code)
	}
	assertContains(t, rec.Body.String(), "Le document « scan.pdf » est un document numérisé : la reconnaissance de caractères n&#39;est pas disponible.")
}
