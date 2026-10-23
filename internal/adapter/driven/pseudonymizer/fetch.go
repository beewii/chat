package pseudonymizer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/bornholm/go-anon/pkg/modelstore"
)

// manifestFile is where modelstore keeps the verified manifest in its cache.
const manifestFile = ".manifest.json"

// Fetch downloads the model, gazetteers and Brown clusters of each language
// into its own directory under dir. modelstore checks the manifest's
// minisign signature against the key embedded in go-anon and every file
// against the manifest's SHA-256; files already cached with the right digest
// are not downloaded again. Fetch then loads the models once and writes the
// manifest version and each file's size and digest to out.
func Fetch(ctx context.Context, dir string, languages []string, out io.Writer) error {
	var paths []string
	for _, language := range languages {
		store, err := openStore(dir, language, false)
		if err != nil {
			return err
		}
		if err := store.Refresh(ctx); err != nil {
			return fmt.Errorf("fetch the signed models manifest: %w", err)
		}
		modelPath, err := store.Get(ctx, language)
		if err != nil {
			return fmt.Errorf("fetch the %s model: %w", language, err)
		}
		gazetteerPaths, err := store.GetGazetteers(ctx, language)
		if err != nil {
			return fmt.Errorf("fetch the %s gazetteers: %w", language, err)
		}
		clustersPath, err := store.GetClusters(ctx, language)
		if err != nil {
			return fmt.Errorf("fetch the %s clusters: %w", language, err)
		}
		paths = append(paths, modelPath)
		for _, path := range gazetteerPaths {
			paths = append(paths, path)
		}
		if clustersPath != "" {
			paths = append(paths, clustersPath)
		}
	}
	if _, err := Open(ctx, dir, languages); err != nil {
		return err
	}

	for _, language := range languages {
		data, err := os.ReadFile(filepath.Join(languageDir(dir, language), manifestFile))
		if err != nil {
			return err
		}
		manifest, err := modelstore.ParseManifest(data)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(out, "go-anon %s models %s in %s\n", language, manifest.Version, languageDir(dir, language)); err != nil {
			return err
		}
	}
	slices.Sort(paths)
	for _, path := range slices.Compact(paths) {
		size, digest, err := describe(path)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(dir, path)
		if err != nil {
			relative = filepath.Base(path)
		}
		if _, err := fmt.Fprintf(out, "%s\t%d bytes\tsha256:%s\n", relative, size, digest); err != nil {
			return err
		}
	}
	return nil
}

func describe(path string) (int64, string, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, "", err
	}
	defer file.Close()
	hash := sha256.New()
	size, err := io.Copy(hash, file)
	if err != nil {
		return 0, "", err
	}
	return size, hex.EncodeToString(hash.Sum(nil)), nil
}
