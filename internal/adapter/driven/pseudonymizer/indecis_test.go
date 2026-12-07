package pseudonymizer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testFile(name, content string) modelFile {
	digest := sha256.Sum256([]byte(content))
	return modelFile{name: name, size: int64(len(content)), sha256: hex.EncodeToString(digest[:])}
}

func TestFetchIndecisChecksEveryFile(t *testing.T) {
	contents := map[string]string{"config.json": `{"a":1}`, "model.safetensors": "weights"}
	files := []modelFile{testFile("config.json", contents["config.json"]), testFile("model.safetensors", contents["model.safetensors"])}
	var requests atomic.Int32
	var served atomic.Pointer[map[string]string]
	served.Store(&contents)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		content, ok := (*served.Load())[strings.TrimPrefix(r.URL.Path, "/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(content))
	}))
	defer server.Close()
	dir := filepath.Join(t.TempDir(), "indecis")

	if err := checkIndecis(dir, files); err == nil {
		t.Fatal("checkIndecis() accepted a missing model")
	}
	paths, err := fetchIndecis(context.Background(), dir, server.URL+"/", files)
	if err != nil || len(paths) != 2 || requests.Load() != 2 {
		t.Fatalf("fetchIndecis() = %v, %v after %d requests", paths, err, requests.Load())
	}
	if err := checkIndecis(dir, files); err != nil {
		t.Fatalf("checkIndecis() after the fetch = %v", err)
	}
	// Files already intact are kept.
	if _, err := fetchIndecis(context.Background(), dir, server.URL+"/", files); err != nil || requests.Load() != 2 {
		t.Errorf("second fetch = %v after %d requests, want none", err, requests.Load())
	}

	// A file altered at the same size is refused, then downloaded again.
	if err := os.WriteFile(filepath.Join(dir, "model.safetensors"), []byte("WEIGHTS"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkIndecis(dir, files); err == nil || !strings.Contains(err.Error(), "model.safetensors") {
		t.Errorf("checkIndecis() of an altered file = %v", err)
	}
	if _, err := fetchIndecis(context.Background(), dir, server.URL+"/", files); err != nil || requests.Load() != 3 {
		t.Errorf("repair fetch = %v after %d requests, want one more", err, requests.Load())
	}

	// A server answering other bytes never replaces a file.
	served.Store(&map[string]string{"config.json": `{"a":2}`, "model.safetensors": "weights"})
	if err := os.Remove(filepath.Join(dir, "config.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := fetchIndecis(context.Background(), dir, server.URL+"/", files); err == nil || !strings.Contains(err.Error(), "sha256") {
		t.Errorf("fetch of altered bytes = %v, want a digest error", err)
	}
	served.Store(&map[string]string{"config.json": `{"a":1}trailing`, "model.safetensors": "weights"})
	if _, err := fetchIndecis(context.Background(), dir, server.URL+"/", files); err == nil || !strings.Contains(err.Error(), "size") {
		t.Errorf("fetch of a longer file = %v, want a size error", err)
	}
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if entry.Name() == "config.json" || strings.HasSuffix(entry.Name(), ".part") {
			t.Errorf("refused download left %s", entry.Name())
		}
	}
}

func testIndecisModel() (*indecisModel, *[]float64) {
	var set []float64
	m := newIndecisModel(nil)
	m.setBias = func(bias float64) { set = append(set, bias) }
	return m, &set
}

func TestIndecisReadingsShareTheBiasInForce(t *testing.T) {
	m, set := testIndecisModel()
	var releases []func()
	for range maxReadings {
		release, err := m.acquire(context.Background(), defaultBias, time.Second)
		if err != nil {
			t.Fatalf("acquire() at the bias in force = %v", err)
		}
		releases = append(releases, release)
	}
	if _, err := m.acquire(context.Background(), defaultBias, 10*time.Millisecond); !errors.Is(err, errModelBusy) {
		t.Errorf("acquire() past maxReadings = %v, want errModelBusy", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := m.acquire(ctx, defaultBias, time.Minute); !errors.Is(err, context.Canceled) {
		t.Errorf("acquire() of a cancelled preview = %v, want context.Canceled", err)
	}
	for _, release := range releases {
		release()
	}
	if len(*set) != 0 || len(m.queue) != 0 || m.reading != 0 {
		t.Errorf("bias set %v, queue %d, readings %d, want none", *set, len(m.queue), m.reading)
	}
}

func TestIndecisBiasChangesBetweenReadingsInTheirOrder(t *testing.T) {
	m, set := testIndecisModel()
	first, err := m.acquire(context.Background(), defaultBias, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan func())
	go func() {
		release, err := m.acquire(context.Background(), 7.5, time.Minute)
		if err != nil {
			t.Errorf("acquire() at another bias = %v", err)
		}
		started <- release
	}()
	// The reading at another bias waits for the one in progress, and the
	// readings behind it wait too, though a slot is free.
	for {
		m.mu.Lock()
		queued := len(m.queue)
		m.mu.Unlock()
		if queued == 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if _, err := m.acquire(context.Background(), defaultBias, 10*time.Millisecond); !errors.Is(err, errModelBusy) {
		t.Errorf("acquire() behind another bias = %v, want errModelBusy", err)
	}
	if len(*set) != 0 {
		t.Fatalf("bias set to %v during a reading", *set)
	}
	first()
	release := <-started
	if len(*set) != 1 || (*set)[0] != 7.5 || m.bias != 7.5 {
		t.Errorf("bias set %v, in force %g, want 7.5 once", *set, m.bias)
	}
	release()
}
