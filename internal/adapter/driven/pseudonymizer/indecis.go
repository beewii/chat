package pseudonymizer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/bornholm/go-anon/pkg/ner"
	"github.com/bornholm/indecis"
	"github.com/bornholm/indecis-ner/recognizer"
)

// The masking model of indecis-ner the plugin downloads by default
// (xolo/plugins/pseudonymizer/model.go): it finds direct and
// quasi-identifiers ("mask") and the special categories of GDPR articles 9
// and 10 ("sensitive"), and types each mask ("entities").
const (
	indecisModelName    = "work-fam-p576"
	indecisModelRelease = "v0.2.0"
	indecisModelURL     = "https://github.com/Bornholm/indecis-ner/releases/download/" + indecisModelRelease + "/"
)

// indecisQuestions are the span questions whose passages are masked, as the
// plugin asks them.
var indecisQuestions = []string{"mask", "sensitive"}

// modelFile is a file of the model release, with the size and digest it is
// checked against.
type modelFile struct {
	name   string
	size   int64
	sha256 string
}

var indecisFiles = []modelFile{
	{"config.json", 475, "e8a7b45c0a48e6e1b5994b901726123591010dff5b9c115b238127dbaee85f7e"},
	{"indecis.json", 1089, "73b9721ec4732605686fff7a61aad599b0aef2e1e0f6e2edf672085c456284f2"},
	{"model.safetensors", 276486560, "042d04a43a1acac4f2dd6db32447a4bb38d9b1303a9ce90cf50a616e446b80a4"},
	{"tokenizer.json", 34363442, "8bd47075711f75a143d1b78e01a41cc65c1c591b00d3cfeffc23db07adce1392"},
}

const (
	// maxReadings bounds the texts the model reads at a time, all previews
	// together: each reading already spreads over every core.
	maxReadings = 2
	// maxReadingWait bounds the wait for a reading slot; past it, the
	// preview fails and the message is sent without one.
	maxReadingWait = 15 * time.Second
	// maxIndecisModels bounds the instances kept, one per bias; past it, the
	// least recently used one is evicted.
	maxIndecisModels = 4
	// downloadTimeout bounds the download of one file.
	downloadTimeout = 30 * time.Minute
)

var (
	errModelBusy     = errors.New("the indecis model is busy")
	errTooManyBiases = fmt.Errorf("%d indecis biases are loading", maxIndecisModels)
)

// indecisDir is where the indecis model is kept under the models directory.
func indecisDir(dir string) string {
	return filepath.Join(dir, "indecis", indecisModelName+"-"+indecisModelRelease)
}

// fetchIndecis downloads into dir the files that are missing or altered and
// returns the path of every file.
func fetchIndecis(ctx context.Context, dir, url string, files []modelFile) ([]string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create the indecis model directory: %w", err)
	}
	paths := make([]string, 0, len(files))
	for _, f := range files {
		path := filepath.Join(dir, f.name)
		if !intact(path, f) {
			if err := download(ctx, url, dir, f); err != nil {
				return nil, fmt.Errorf("fetch the indecis model file %s: %w", f.name, err)
			}
		}
		paths = append(paths, path)
	}
	return paths, nil
}

// checkIndecis fails unless every file is in dir with its size and digest.
func checkIndecis(dir string, files []modelFile) error {
	for _, f := range files {
		if !intact(filepath.Join(dir, f.name), f) {
			return fmt.Errorf("indecis model file %s missing or altered", f.name)
		}
	}
	return nil
}

// intact reports whether path holds f, by its size and digest.
func intact(path string, f modelFile) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	if st, err := file.Stat(); err != nil || st.Size() != f.size {
		return false
	}
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		return false
	}
	return hex.EncodeToString(digest.Sum(nil)) == f.sha256
}

// downloadClient gives up on a server that does not answer.
var downloadClient = func() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 30 * time.Second
	return &http.Client{Transport: transport}
}()

// download writes f next to its final path, checks its size and digest, then
// renames it: an interrupted or altered download never takes its place.
func download(ctx context.Context, url, dir string, f modelFile) error {
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+f.name, nil)
	if err != nil {
		return err
	}
	res, err := downloadClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status %s", res.Status)
	}
	tmp, err := os.CreateTemp(dir, f.name+".*.part")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, digest), io.LimitReader(res.Body, f.size+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if n != f.size {
		return fmt.Errorf("size %d, want %d", n, f.size)
	}
	if got := hex.EncodeToString(digest.Sum(nil)); got != f.sha256 {
		return fmt.Errorf("sha256 %s, want %s", got, f.sha256)
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, f.name))
}

// indecisModels loads the model once per bias, which is set on the model
// and must not change during a reading, and keeps at most maxIndecisModels
// of them. The readings of every instance share the slots of readings.
type indecisModels struct {
	dir      string
	readings chan struct{}

	mu      sync.Mutex
	loading map[float64]*modelLoad
	// uses orders the instances by their last use.
	uses uint64
}

type modelLoad struct {
	done  chan struct{}
	model *indecis.Model
	err   error
	used  uint64
}

func newIndecisModels(dir string) *indecisModels {
	return &indecisModels{dir: dir, readings: make(chan struct{}, maxReadings), loading: map[float64]*modelLoad{}}
}

// get returns the model at bias, loading it on the first call. The load goes
// on when ctx ends, so that the next preview finds it done; a failed load is
// tried again by the next call. A new bias evicts the least recently used
// loaded instance once maxIndecisModels are kept; a reading in progress keeps
// its instance until it ends. It fails with errTooManyBiases only while every
// kept instance is still loading.
func (m *indecisModels) get(ctx context.Context, bias float64) (*indecis.Model, error) {
	m.mu.Lock()
	m.uses++
	load, ok := m.loading[bias]
	if !ok {
		if len(m.loading) >= maxIndecisModels && !m.evict() {
			m.mu.Unlock()
			return nil, errTooManyBiases
		}
		load = &modelLoad{done: make(chan struct{})}
		m.loading[bias] = load
		go func() {
			defer close(load.done)
			load.model, load.err = indecis.Load(m.dir, indecis.WithInt8(),
				indecis.WithSpanBias("mask", bias), indecis.WithSpanBias("sensitive", bias))
			if load.err != nil {
				load.err = fmt.Errorf("load the indecis model: %w", load.err)
				m.mu.Lock()
				delete(m.loading, bias)
				m.mu.Unlock()
			}
		}()
	}
	load.used = m.uses
	m.mu.Unlock()
	select {
	case <-load.done:
		return load.model, load.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// evict removes the least recently used instance whose load ended, and
// reports whether there was one. It must be called with m.mu held.
func (m *indecisModels) evict() bool {
	var oldest float64
	var found *modelLoad
	for bias, load := range m.loading {
		select {
		case <-load.done:
		default:
			continue
		}
		if found == nil || load.used < found.used {
			oldest, found = bias, load
		}
	}
	if found == nil {
		return false
	}
	delete(m.loading, oldest)
	return true
}

// recognizer reads with the model at cfg's bias as the plugin's
// indecisRecognizer does: the identifiers and secrets found by regular
// expression are added to the passages it masks, then the span size and
// block list filters apply; the confidence threshold is the recognizer's.
func (m *indecisModels) recognizer(ctx context.Context, cfg config) (gatedRecognizer, error) {
	model, err := m.get(ctx, cfg.Bias)
	if err != nil {
		return gatedRecognizer{}, err
	}
	var filters []ner.EntityFilter
	if cfg.BuiltinRegexPatterns {
		filters = append(filters, ner.RegexEntityFilter(builtinRegexPatterns(cfg)))
	}
	if cfg.BuiltinSecretPatterns {
		filters = append(filters, ner.RegexEntityFilter(ner.SecretPatterns()))
	}
	rec := recognizer.New(model, indecisQuestions, append(filters, postFilters(cfg)...)...)
	rec.MinConfidence = cfg.MinConfidence
	return gatedRecognizer{rec: rec, readings: m.readings, wait: maxReadingWait}, nil
}

// gatedRecognizer reads a text with the model once a reading slot is free.
type gatedRecognizer struct {
	rec      *recognizer.Recognizer
	readings chan struct{}
	wait     time.Duration
}

func (g gatedRecognizer) Recognize(ctx context.Context, text string) ([]ner.Entity, error) {
	timer := time.NewTimer(g.wait)
	defer timer.Stop()
	select {
	case g.readings <- struct{}{}:
	case <-timer.C:
		return nil, errModelBusy
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-g.readings }()
	return g.rec.Recognize(ctx, text)
}
