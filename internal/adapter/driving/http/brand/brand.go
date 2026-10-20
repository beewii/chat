package brand

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/beewii/chat/internal/adapter/driving/http/components"
)

// Prefix is the URL path every brand file is served under.
const Prefix = "/brand/"

const (
	maxImageBytes      = 512 << 10
	maxStylesheetBytes = 64 << 10
	maxAssetBytes      = 2 << 20
	maxAssetsBytes     = 8 << 20
	maxAssets          = 32
)

// filePolicy is the CSP of a brand response. A brand SVG opened on its own is
// a document: it runs nothing and loads nothing.
const filePolicy = "default-src 'none'; style-src 'unsafe-inline'; img-src data:; sandbox"

var imageTypes = map[string]string{
	".svg": "image/svg+xml",
	".png": "image/png",
	".ico": "image/x-icon",
}

var assetTypes = map[string]string{
	".woff2": "font/woff2",
	".woff":  "font/woff",
	".svg":   "image/svg+xml",
	".png":   "image/png",
	".webp":  "image/webp",
	".jpg":   "image/jpeg",
	".jpeg":  "image/jpeg",
}

var (
	assetName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)
	// The page CSP allows same-origin styles and fonts only, so a stylesheet
	// that reaches another origin would fail in the browser. It is refused at
	// startup instead.
	externalReference = regexp.MustCompile(`(?i)@import|url\(\s*['"]?\s*([a-z][a-z0-9+.-]*:|//)`)
)

// Config names what the deployment configures. Empty file paths mean the
// brand has no such file.
type Config struct {
	Name           string
	Tagline        string
	SourceURL      string
	LogoFile       string
	FaviconFile    string
	StylesheetFile string
	AssetsDir      string
}

type file struct {
	body        []byte
	contentType string
	etag        string
	immutable   bool
}

// Pack is a loaded brand: what templates show and the files served under
// Prefix. Its zero value is the default brand without files.
type Pack struct {
	brand components.Brand
	files map[string]file
}

// Load reads and validates every configured file once, so a bad brand stops
// the server at startup instead of breaking pages later.
func Load(config Config) (Pack, error) {
	pack := Pack{
		brand: components.Brand{Name: config.Name, Tagline: config.Tagline, SourceURL: config.SourceURL},
		files: map[string]file{},
	}
	var errs []error
	// Every page links to the source, so only an https URL is accepted.
	if config.SourceURL != "" {
		if source, err := url.Parse(config.SourceURL); err != nil || source.Scheme != "https" || source.Host == "" {
			errs = append(errs, fmt.Errorf("source URL %q must be an absolute https URL", config.SourceURL))
		}
	}
	if config.LogoFile != "" {
		href, err := pack.addHashed("logo", config.LogoFile, maxImageBytes, imageTypes, validateImage)
		errs = append(errs, err)
		pack.brand.LogoURL = href
	}
	if config.FaviconFile != "" {
		href, err := pack.addHashed("favicon", config.FaviconFile, maxImageBytes, imageTypes, validateImage)
		errs = append(errs, err)
		pack.brand.FaviconURL = href
	}
	if config.StylesheetFile != "" {
		href, err := pack.addHashed("theme", config.StylesheetFile, maxStylesheetBytes, map[string]string{".css": "text/css; charset=utf-8"}, validateStylesheet)
		errs = append(errs, err)
		pack.brand.StylesheetURL = href
	}
	if config.AssetsDir != "" {
		errs = append(errs, pack.addAssets(config.AssetsDir))
	}
	if err := errors.Join(errs...); err != nil {
		return Pack{}, fmt.Errorf("load brand: %w", err)
	}
	return pack, nil
}

// Brand returns what templates show.
func (p Pack) Brand() components.Brand { return p.brand }

func (p Pack) addHashed(name, filename string, limit int64, types map[string]string, validate func(string, []byte) error) (string, error) {
	extension := strings.ToLower(filepath.Ext(filename))
	contentType, ok := types[extension]
	if !ok {
		return "", fmt.Errorf("%s file %q must end with one of %s", name, filename, extensions(types))
	}
	body, err := readLimited(os.DirFS(filepath.Dir(filename)), filepath.Base(filename), limit)
	if err != nil {
		return "", fmt.Errorf("%s file: %w", name, err)
	}
	if err := validate(extension, body); err != nil {
		return "", fmt.Errorf("%s file %q: %w", name, filename, err)
	}
	sum := sha256.Sum256(body)
	urlPath := Prefix + name + "-" + hex.EncodeToString(sum[:6]) + extension
	p.files[urlPath] = file{body: body, contentType: contentType, etag: `"` + hex.EncodeToString(sum[:16]) + `"`, immutable: true}
	return urlPath, nil
}

// addAssets reads the flat directory a stylesheet references with relative
// URLs, such as url(assets/brand.woff2). os.Root keeps every read inside it.
func (p Pack) addAssets(dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("assets directory: %w", err)
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return fmt.Errorf("assets directory: %w", err)
	}
	var total int64
	count := 0
	for _, entry := range entries {
		name := entry.Name()
		// Hidden entries include the ..data links of Kubernetes volumes.
		if strings.HasPrefix(name, ".") {
			continue
		}
		info, err := root.Stat(name)
		if err != nil {
			return fmt.Errorf("asset %q: %w", name, err)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("asset %q must be a regular file; the assets directory is flat", name)
		}
		contentType, ok := assetTypes[strings.ToLower(path.Ext(name))]
		if !ok || !assetName.MatchString(name) {
			return fmt.Errorf("asset %q must be named with letters, digits, dots, dashes or underscores and end with one of %s", name, extensions(assetTypes))
		}
		if count++; count > maxAssets {
			return fmt.Errorf("assets directory holds more than %d files", maxAssets)
		}
		body, err := readLimited(root.FS(), name, maxAssetBytes)
		if err != nil {
			return fmt.Errorf("asset: %w", err)
		}
		if total += int64(len(body)); total > maxAssetsBytes {
			return fmt.Errorf("assets directory exceeds %d bytes", maxAssetsBytes)
		}
		sum := sha256.Sum256(body)
		p.files[Prefix+"assets/"+name] = file{body: body, contentType: contentType, etag: `"` + hex.EncodeToString(sum[:16]) + `"`}
	}
	return nil
}

func readLimited(fileSystem fs.FS, name string, limit int64) ([]byte, error) {
	opened, err := fileSystem.Open(name)
	if err != nil {
		return nil, err
	}
	defer opened.Close()
	body, err := io.ReadAll(io.LimitReader(opened, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read %q: %w", name, err)
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("%q exceeds %d bytes", name, limit)
	}
	if len(body) == 0 {
		return nil, fmt.Errorf("%q is empty", name)
	}
	return body, nil
}

func validateImage(extension string, body []byte) error {
	switch extension {
	case ".png":
		if !bytes.HasPrefix(body, []byte("\x89PNG\r\n\x1a\n")) {
			return errors.New("is not a PNG image")
		}
	case ".ico":
		if !bytes.HasPrefix(body, []byte{0, 0, 1, 0}) {
			return errors.New("is not an ICO image")
		}
	case ".svg":
		if !utf8.Valid(body) || !bytes.Contains(body, []byte("<svg")) {
			return errors.New("is not an SVG image")
		}
	}
	return nil
}

func validateStylesheet(_ string, body []byte) error {
	if !utf8.Valid(body) {
		return errors.New("is not UTF-8 text")
	}
	if externalReference.Match(body) {
		return errors.New("must not use @import or absolute URLs: the content security policy allows same-origin styles and fonts only; reference files of the assets directory with relative URLs")
	}
	return nil
}

func extensions(types map[string]string) string {
	names := make([]string, 0, len(types))
	for extension := range types {
		names = append(names, extension)
	}
	slices.Sort(names)
	return strings.Join(names, ", ")
}

// ServeHTTP serves the brand files. Hashed URLs never change content, so they
// are cached for a year; assets keep their names and are revalidated daily.
func (p Pack) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	served, ok := p.files[r.URL.Path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	header := w.Header()
	header.Set("Content-Security-Policy", filePolicy)
	header.Set("Content-Type", served.contentType)
	header.Set("ETag", served.etag)
	if served.immutable {
		header.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		header.Set("Cache-Control", "public, max-age=86400")
	}
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(served.body))
}
