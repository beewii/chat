package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/beewii/chat/internal/adapter/driven/pseudonymizer"
	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
)

// maxPreviewBytes bounds the text read by pseudonymization preview.
const maxPreviewBytes = 1 << 20

// maxPreviewConfigBytes bounds the plugin configuration preview reads.
const maxPreviewConfigBytes = 64 << 10

func newPseudonymizationCommand(options Options) *cobra.Command {
	root := &cobra.Command{Use: "pseudonymization", Short: "Manage the pseudonymization preview models", Args: cobra.NoArgs}
	root.AddCommand(&cobra.Command{
		Use:   "fetch",
		Short: "Download and verify the pseudonymization models",
		Long: "Download the models of CHAT_PSEUDONYMIZATION_ENGINES into CHAT_PSEUDONYMIZATION_MODELS_DIR: for crf,\n" +
			"the go-anon model, gazetteers and Brown clusters of each of CHAT_PSEUDONYMIZATION_LANGUAGES, whose\n" +
			"manifest signature and file digests are verified; for indecis, the pinned indecis-ner model release,\n" +
			"whose file sizes and digests are verified. Files already present are kept.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := options.LoadConfig()
			if err != nil {
				return err
			}
			return options.FetchPseudonymizationModels(cmd.Context(), cfg.PseudonymizationModelsDir, cfg.PseudonymizationLanguages, cfg.PseudonymizationEngines, options.Out)
		},
	})
	var configFile string
	preview := &cobra.Command{
		Use:   "preview",
		Short: "Pseudonymize standard input and print the replacements",
		Long: "Pseudonymize standard input (UTF-8, at most 1 MiB) with the downloaded models and a configuration of\n" +
			"Xolo's pseudonymizer plugin (--config, a JSON file; its defaults otherwise), then print the text and one\n" +
			"\"kind<TAB>pseudonym<TAB>original value\" line per replacement. Only the models of the engine the\n" +
			"configuration names are loaded.\n" +
			"This local diagnostic tool prints the sensitive values it finds on standard output; it logs nothing.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			input, err := io.ReadAll(io.LimitReader(options.In, maxPreviewBytes+1))
			if err != nil {
				return err
			}
			if len(input) > maxPreviewBytes {
				return errors.New("standard input exceeds 1 MiB")
			}
			if !utf8.Valid(input) {
				return errors.New("standard input must be UTF-8 text")
			}
			step := chatdomain.PluginStep{Plugin: chatdomain.PluginPseudonymizer, Config: []byte("{}")}
			if configFile != "" {
				if step.Config, err = readPreviewConfig(configFile); err != nil {
					return err
				}
			}
			cfg, err := options.LoadConfig()
			if err != nil {
				return err
			}
			// Only the engine the configuration names is opened: a crf
			// preview does not need the indecis model, nor the reverse.
			engines := []string{pseudonymizer.StepEngine(step.Config)}
			engine, err := options.OpenPseudonymizer(cmd.Context(), cfg.PseudonymizationModelsDir, cfg.PseudonymizationLanguages, engines)
			if err != nil {
				return err
			}
			if err := engine.Check(step.Config); err != nil {
				return fmt.Errorf("the gateway would pass the text through as typed: %w", err)
			}
			text := string(input)
			result, err := engine.Pseudonymize(cmd.Context(), []chatdomain.PluginStep{step}, text, nil, text)
			if err != nil {
				return err
			}
			var output strings.Builder
			output.WriteString(result.Text)
			if !strings.HasSuffix(result.Text, "\n") {
				output.WriteString("\n")
			}
			if len(result.Replacements) > 0 {
				output.WriteString("\n")
			}
			for _, replacement := range result.Replacements {
				fmt.Fprintf(&output, "%s\t%s\t%s\n", replacement.Kind, replacement.Replacement, replacement.Original)
			}
			_, err = io.WriteString(options.Out, output.String())
			return err
		},
	}
	preview.Flags().StringVar(&configFile, "config", "", "JSON file holding the configuration of a pseudonymizer node")
	root.AddCommand(preview)
	return root
}

func readPreviewConfig(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxPreviewConfigBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxPreviewConfigBytes {
		return nil, errors.New("the pseudonymizer configuration exceeds 64 KiB")
	}
	return data, nil
}
