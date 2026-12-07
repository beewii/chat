package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/beewii/chat/internal/config"
	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
	chatdriven "github.com/beewii/chat/internal/core/chat/port/driven"
)

// cliPseudonymizer replaces "Jean" and records the configuration it got and
// the engines it was opened with.
type cliPseudonymizer struct {
	config  string
	engines []string
}

func (p *cliPseudonymizer) Pseudonymize(_ context.Context, steps []chatdomain.PluginStep, _ string, _ []byte, text string) (chatdomain.Pseudonymized, error) {
	p.config = string(steps[0].Config)
	return chatdomain.Pseudonymized{
		Text:         strings.ReplaceAll(text, "Jean", "⟦PERSON_1_x⟧"),
		Replacements: []chatdomain.Replacement{{Kind: chatdomain.ReplacementPerson, Original: "Jean", Replacement: "⟦PERSON_1_x⟧"}},
	}, nil
}

func (p *cliPseudonymizer) Check(config []byte) error {
	if string(config) == `{"verification_on_leak":"warn"}` {
		return errors.New("invalid configuration")
	}
	return nil
}

func pseudonymizationCommand(t *testing.T, input string, engine *cliPseudonymizer, args ...string) (string, error) {
	t.Helper()
	var output bytes.Buffer
	command := New(Options{
		Out: &output,
		Err: io.Discard,
		In:  strings.NewReader(input),
		LoadConfig: func() (config.Config, error) {
			return config.Config{PseudonymizationModelsDir: "/models", PseudonymizationLanguages: []string{"fr", "en"}, PseudonymizationEngines: []string{"crf", "indecis"}}, nil
		},
		FetchPseudonymizationModels: func(_ context.Context, dir string, languages, engines []string, out io.Writer) error {
			if dir != "/models" || !slices.Equal(languages, []string{"fr", "en"}) || !slices.Equal(engines, []string{"crf", "indecis"}) {
				t.Errorf("fetch into %s for %v and %v", dir, languages, engines)
			}
			_, err := io.WriteString(out, "fetched\n")
			return err
		},
		OpenPseudonymizer: func(_ context.Context, dir string, languages, engines []string) (chatdriven.Pseudonymizer, error) {
			if dir != "/models" || !slices.Equal(languages, []string{"fr", "en"}) {
				t.Errorf("open %s for %v", dir, languages)
			}
			engine.engines = engines
			return engine, nil
		},
	})
	command.SetArgs(append([]string{"pseudonymization"}, args...))
	err := command.Execute()
	return output.String(), err
}

func TestPseudonymizationFetchUsesTheConfiguredModels(t *testing.T) {
	if output, err := pseudonymizationCommand(t, "", &cliPseudonymizer{}, "fetch"); err != nil || output != "fetched\n" {
		t.Fatalf("fetch = %q, %v", output, err)
	}
}

func TestPseudonymizationPreviewPrintsTheReplacements(t *testing.T) {
	engine := &cliPseudonymizer{}
	output, err := pseudonymizationCommand(t, "Je suis Jean", engine, "preview")
	if err != nil {
		t.Fatalf("preview error = %v", err)
	}
	if output != "Je suis ⟦PERSON_1_x⟧\n\nperson\t⟦PERSON_1_x⟧\tJean\n" || engine.config != "{}" || !slices.Equal(engine.engines, []string{"crf"}) {
		t.Errorf("preview = %q with configuration %q and engines %v", output, engine.config, engine.engines)
	}

	// Only the engine the configuration names is opened, not every
	// configured one.
	indecis := filepath.Join(t.TempDir(), "indecis.json")
	if err := os.WriteFile(indecis, []byte(`{"engine":"indecis"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := pseudonymizationCommand(t, "Jean", engine, "preview", "--config", indecis); err != nil || !slices.Equal(engine.engines, []string{"indecis"}) {
		t.Errorf("preview with an indecis configuration: %v, engines %v", err, engine.engines)
	}

	file := filepath.Join(t.TempDir(), "node.json")
	if err := os.WriteFile(file, []byte(`{"skip_types":["MISC"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := pseudonymizationCommand(t, "Jean", engine, "preview", "--config", file); err != nil || engine.config != `{"skip_types":["MISC"]}` {
		t.Errorf("preview with --config: %v, configuration %q", err, engine.config)
	}

	refused := filepath.Join(t.TempDir(), "refused.json")
	if err := os.WriteFile(refused, []byte(`{"verification_on_leak":"warn"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := pseudonymizationCommand(t, "Jean", engine, "preview", "--config", refused); err == nil || !strings.Contains(err.Error(), "pass the text through") {
		t.Errorf("preview of a refused configuration error = %v", err)
	}
	if _, err := pseudonymizationCommand(t, "\xff", engine, "preview"); err == nil {
		t.Error("non-UTF-8 input accepted")
	}
	if _, err := pseudonymizationCommand(t, strings.Repeat("a", maxPreviewBytes+1), engine, "preview"); err == nil {
		t.Error("oversized input accepted")
	}
}
