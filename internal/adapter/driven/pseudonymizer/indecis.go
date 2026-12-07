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
	"slices"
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
	// maxReadingWait bounds the wait for a reading to start; past it, the
	// preview fails and the message is sent without one.
	maxReadingWait = 15 * time.Second
	// downloadTimeout bounds the download of one file.
	downloadTimeout = 30 * time.Minute
)

var errModelBusy = errors.New("the indecis model is busy")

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

// loadIndecis loads the model in dir at the plugin's default bias.
func loadIndecis(dir string) (*indecis.Model, error) {
	options := []indecis.Option{indecis.WithInt8()}
	for _, question := range indecisQuestions {
		options = append(options, indecis.WithSpanBias(question, defaultBias))
	}
	model, err := indecis.Load(dir, options...)
	if err != nil {
		return nil, fmt.Errorf("load the indecis model: %w", err)
	}
	return model, nil
}

// indecisModel serves every bias with one instance of the model: the bias
// only weighs the decoding of passages once the model has read the text, and
// SetSpanBias changes it between readings, never during one. Readings start
// in their order of arrival: those at the bias in force run together, up to
// maxReadings, and a reading at another bias waits until none runs, the
// readings behind it waiting too, so that it is never starved.
type indecisModel struct {
	model   *indecis.Model
	setBias func(bias float64)

	mu      sync.Mutex
	bias    float64
	reading int
	queue   []*waiter
	// changed is closed, then replaced, when a reading ends or a waiter
	// leaves the queue.
	changed chan struct{}
}

type waiter struct{ bias float64 }

func newIndecisModel(model *indecis.Model) *indecisModel {
	return &indecisModel{
		model: model,
		setBias: func(bias float64) {
			for _, question := range indecisQuestions {
				model.SetSpanBias(question, bias)
			}
		},
		bias:    defaultBias,
		changed: make(chan struct{}),
	}
}

// acquire waits, at most wait, until a reading at bias may start, and
// returns the function that ends it.
func (m *indecisModel) acquire(ctx context.Context, bias float64, wait time.Duration) (func(), error) {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	w := &waiter{bias: bias}
	m.mu.Lock()
	m.queue = append(m.queue, w)
	for m.queue[0] != w || (m.reading > 0 && (bias != m.bias || m.reading >= maxReadings)) {
		changed := m.changed
		m.mu.Unlock()
		var err error
		select {
		case <-changed:
		case <-timer.C:
			err = errModelBusy
		case <-ctx.Done():
			err = ctx.Err()
		}
		m.mu.Lock()
		if err != nil {
			m.leave(w)
			m.mu.Unlock()
			return nil, err
		}
	}
	m.leave(w)
	if bias != m.bias {
		m.setBias(bias)
		m.bias = bias
	}
	m.reading++
	m.mu.Unlock()
	return m.release, nil
}

// leave removes w from the queue: the waiter behind it may start. It must be
// called with m.mu held.
func (m *indecisModel) leave(w *waiter) {
	m.queue = slices.DeleteFunc(m.queue, func(q *waiter) bool { return q == w })
	m.wake()
}

func (m *indecisModel) release() {
	m.mu.Lock()
	m.reading--
	m.wake()
	m.mu.Unlock()
}

// wake wakes every waiter. It must be called with m.mu held.
func (m *indecisModel) wake() {
	close(m.changed)
	m.changed = make(chan struct{})
}

// recognizer reads with the model at cfg's bias as the plugin's
// indecisRecognizer does: the identifiers and secrets found by regular
// expression are added to the passages it masks, then the span size and
// block list filters apply; the confidence threshold is the recognizer's.
func (m *indecisModel) recognizer(cfg config) gatedRecognizer {
	var filters []ner.EntityFilter
	if cfg.BuiltinRegexPatterns {
		filters = append(filters, ner.RegexEntityFilter(builtinRegexPatterns(cfg)))
	}
	if cfg.BuiltinSecretPatterns {
		filters = append(filters, ner.RegexEntityFilter(ner.SecretPatterns()))
	}
	rec := recognizer.New(m.model, indecisQuestions, append(filters, postFilters(cfg)...)...)
	rec.MinConfidence = cfg.MinConfidence
	return gatedRecognizer{rec: rec, model: m, bias: cfg.Bias, wait: maxReadingWait}
}

// gatedRecognizer reads a text with the model once a reading at its bias may
// start.
type gatedRecognizer struct {
	rec   *recognizer.Recognizer
	model *indecisModel
	bias  float64
	wait  time.Duration
}

func (g gatedRecognizer) Recognize(ctx context.Context, text string) ([]ner.Entity, error) {
	release, err := g.model.acquire(ctx, g.bias, g.wait)
	if err != nil {
		return nil, err
	}
	defer release()
	return g.rec.Recognize(ctx, text)
}
