package brand

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	pngImage = "\x89PNG\r\n\x1a\nrest"
	svgImage = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"/>`
)

func writeFile(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func fullConfig(t *testing.T) Config {
	t.Helper()
	dir := t.TempDir()
	assets := filepath.Join(dir, "assets")
	writeFile(t, assets, "brand.woff2", "font")
	writeFile(t, assets, ".hidden", "ignored")
	return Config{
		Name:           "Acme",
		Tagline:        "par Acme",
		SourceURL:      "https://git.example.org/chat",
		LogoFile:       writeFile(t, dir, "logo.svg", svgImage),
		FaviconFile:    writeFile(t, dir, "favicon.png", pngImage),
		StylesheetFile: writeFile(t, dir, "theme.css", `@font-face { font-family: "Brand"; src: url("assets/brand.woff2") format("woff2"); } :root { --palette-primary-600: #0a5bd4; }`),
		AssetsDir:      assets,
	}
}

func TestLoadServesEveryConfiguredFile(t *testing.T) {
	pack, err := Load(fullConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	brand := pack.Brand()
	if brand.Name != "Acme" || brand.Tagline != "par Acme" || brand.SourceURL != "https://git.example.org/chat" {
		t.Fatalf("brand = %+v", brand)
	}
	for url, contentType := range map[string]string{
		brand.LogoURL:                 "image/svg+xml",
		brand.FaviconURL:              "image/png",
		brand.StylesheetURL:           "text/css; charset=utf-8",
		Prefix + "assets/brand.woff2": "font/woff2",
	} {
		if !strings.HasPrefix(url, Prefix) {
			t.Fatalf("url %q is outside %s", url, Prefix)
		}
		rec := httptest.NewRecorder()
		pack.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != contentType {
			t.Fatalf("GET %s status=%d type=%q", url, rec.Code, rec.Header().Get("Content-Type"))
		}
		if rec.Header().Get("Content-Security-Policy") != filePolicy || rec.Header().Get("ETag") == "" {
			t.Fatalf("GET %s headers=%v", url, rec.Header())
		}
	}
	if !strings.HasPrefix(brand.LogoURL, Prefix+"logo-") || !strings.HasSuffix(brand.LogoURL, ".svg") {
		t.Fatalf("logo URL %q is not content-hashed", brand.LogoURL)
	}
}

func TestServeCachesByHashAndRevalidatesAssets(t *testing.T) {
	pack, err := Load(fullConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	get := func(url, etag string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, url, nil)
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		rec := httptest.NewRecorder()
		pack.ServeHTTP(rec, req)
		return rec
	}
	hashed := get(pack.Brand().StylesheetURL, "")
	if hashed.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatalf("hashed cache = %q", hashed.Header().Get("Cache-Control"))
	}
	asset := get(Prefix+"assets/brand.woff2", "")
	if asset.Header().Get("Cache-Control") != "public, max-age=86400" {
		t.Fatalf("asset cache = %q", asset.Header().Get("Cache-Control"))
	}
	if rec := get(Prefix+"assets/brand.woff2", asset.Header().Get("ETag")); rec.Code != http.StatusNotModified {
		t.Fatalf("revalidation status=%d", rec.Code)
	}
	for _, url := range []string{Prefix + "assets/.hidden", Prefix + "logo.svg", Prefix + "assets/../theme.css"} {
		if rec := get(url, ""); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s status=%d", url, rec.Code)
		}
	}
}

func TestZeroPackIsTheDefaultBrandWithoutFiles(t *testing.T) {
	var pack Pack
	if brand := pack.Brand(); brand.LogoURL != "" || brand.StylesheetURL != "" {
		t.Fatalf("zero brand = %+v", brand)
	}
	rec := httptest.NewRecorder()
	pack.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, Prefix+"anything.css", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status=%d", rec.Code)
	}
}

func TestLoadRefusesInvalidBrands(t *testing.T) {
	for name, mutate := range map[string]func(t *testing.T, config *Config){
		"script source URL": func(t *testing.T, config *Config) { config.SourceURL = "javascript:alert(1)" },
		"http source URL":   func(t *testing.T, config *Config) { config.SourceURL = "http://git.example.org/chat" },
		"missing logo":      func(t *testing.T, config *Config) { config.LogoFile = filepath.Join(t.TempDir(), "logo.svg") },
		"logo type":         func(t *testing.T, config *Config) { config.LogoFile = writeFile(t, t.TempDir(), "logo.gif", "GIF89a") },
		"fake png": func(t *testing.T, config *Config) {
			config.FaviconFile = writeFile(t, t.TempDir(), "icon.png", svgImage)
		},
		"fake ico": func(t *testing.T, config *Config) {
			config.FaviconFile = writeFile(t, t.TempDir(), "icon.ico", pngImage)
		},
		"fake svg": func(t *testing.T, config *Config) {
			config.LogoFile = writeFile(t, t.TempDir(), "logo.svg", "<html></html>")
		},
		"empty logo": func(t *testing.T, config *Config) { config.LogoFile = writeFile(t, t.TempDir(), "logo.svg", "") },
		"large logo": func(t *testing.T, config *Config) {
			config.LogoFile = writeFile(t, t.TempDir(), "logo.png", pngImage+strings.Repeat("x", maxImageBytes))
		},
		"large stylesheet": func(t *testing.T, config *Config) {
			config.StylesheetFile = writeFile(t, t.TempDir(), "theme.css", strings.Repeat("a", maxStylesheetBytes+1))
		},
		"stylesheet import": func(t *testing.T, config *Config) {
			config.StylesheetFile = writeFile(t, t.TempDir(), "theme.css", `@import "other.css";`)
		},
		"stylesheet remote font": func(t *testing.T, config *Config) {
			config.StylesheetFile = writeFile(t, t.TempDir(), "theme.css", `@font-face { src: url( 'https://fonts.example.com/a.woff2'); }`)
		},
		"stylesheet protocol-relative": func(t *testing.T, config *Config) {
			config.StylesheetFile = writeFile(t, t.TempDir(), "theme.css", `body { background: url(//cdn.example.com/a.png); }`)
		},
		"stylesheet data URL": func(t *testing.T, config *Config) {
			config.StylesheetFile = writeFile(t, t.TempDir(), "theme.css", `body { background: url(data:image/png;base64,AA==); }`)
		},
		"missing assets": func(t *testing.T, config *Config) { config.AssetsDir = filepath.Join(t.TempDir(), "none") },
		"asset type": func(t *testing.T, config *Config) {
			writeFile(t, config.AssetsDir, "script.js", "alert(1)")
		},
		"nested asset": func(t *testing.T, config *Config) {
			writeFile(t, config.AssetsDir, "fonts/brand.woff2", "font")
		},
		"asset name": func(t *testing.T, config *Config) {
			writeFile(t, config.AssetsDir, "brand font.woff2", "font")
		},
		"large asset": func(t *testing.T, config *Config) {
			writeFile(t, config.AssetsDir, "large.woff2", strings.Repeat("x", maxAssetBytes+1))
		},
		"too many assets": func(t *testing.T, config *Config) {
			for i := range maxAssets {
				writeFile(t, config.AssetsDir, "font"+strings.Repeat("a", i+1)+".woff2", "font")
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			config := fullConfig(t)
			mutate(t, &config)
			if _, err := Load(config); err == nil {
				t.Fatal("invalid brand accepted")
			}
		})
	}
}

func TestAssetsStayInsideTheirDirectory(t *testing.T) {
	config := fullConfig(t)
	outside := writeFile(t, t.TempDir(), "secret.woff2", "secret")
	if err := os.Symlink(outside, filepath.Join(config.AssetsDir, "escape.woff2")); err != nil {
		t.Skip("symbolic links unavailable:", err)
	}
	if _, err := Load(config); err == nil {
		t.Fatal("an asset link escaping the directory was accepted")
	}
}
