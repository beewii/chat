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

func TestGatedRecognizerGivesUpWhenEverySlotIsTaken(t *testing.T) {
	readings := make(chan struct{}, 1)
	readings <- struct{}{}
	gated := gatedRecognizer{readings: readings, wait: 10 * time.Millisecond}
	if _, err := gated.Recognize(context.Background(), "Bonjour"); !errors.Is(err, errModelBusy) {
		t.Errorf("Recognize() with every slot taken = %v, want errModelBusy", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	gated.wait = time.Minute
	if _, err := gated.Recognize(ctx, "Bonjour"); !errors.Is(err, context.Canceled) {
		t.Errorf("Recognize() of a cancelled preview = %v, want context.Canceled", err)
	}
}

func TestIndecisModelsEvictTheLeastRecentlyUsedBias(t *testing.T) {
	models := newIndecisModels(t.TempDir())
	loaded := func() *modelLoad {
		load := &modelLoad{done: make(chan struct{})}
		close(load.done)
		return load
	}
	for bias := range maxIndecisModels {
		models.loading[float64(bias)] = loaded()
	}
	// Bias 0 is used last: bias 1 becomes the least recently used.
	for _, bias := range []float64{1, 2, 3, 0} {
		if _, err := models.get(context.Background(), bias); err != nil {
			t.Fatalf("get(%g) of a loaded model = %v", bias, err)
		}
	}
	// The directory holds no model: the load of the new bias fails and is
	// forgotten, but the eviction it made room with stays.
	if _, err := models.get(context.Background(), 7.5); err == nil || errors.Is(err, errTooManyBiases) {
		t.Fatalf("get() of a fifth bias = %v, want a load error", err)
	}
	if _, ok := models.loading[1]; ok || len(models.loading) != maxIndecisModels-1 {
		t.Errorf("kept biases = %v, want bias 1 evicted", models.loading)
	}
}

func TestIndecisModelsAreBoundedPerBias(t *testing.T) {
	models := newIndecisModels(t.TempDir())
	for bias := range maxIndecisModels {
		// The directory holds no model: each load fails and is forgotten.
		if _, err := models.get(context.Background(), float64(bias)); err == nil {
			t.Fatalf("get(%d) loaded a model from an empty directory", bias)
		}
	}
	models.loading = map[float64]*modelLoad{}
	for bias := range maxIndecisModels {
		models.loading[float64(bias)] = &modelLoad{done: make(chan struct{})}
	}
	if _, err := models.get(context.Background(), 9); !errors.Is(err, errTooManyBiases) {
		t.Errorf("get() past the bound = %v, want errTooManyBiases", err)
	}
}
