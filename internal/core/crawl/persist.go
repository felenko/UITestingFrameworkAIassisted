package crawl

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Save writes result as indented JSON to <outDir>/crawls/<timestamp>.json and
// returns the path written — the backing store the GUI Crawl panel reads
// from so a finished crawl can be reopened without a live pipe.
func Save(result *Result, outDir string) (string, error) {
	dir := filepath.Join(outDir, "crawls")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("crawl: create output dir: %w", err)
	}

	path := filepath.Join(dir, result.StartedAt.Format("20060102-150405")+".json")

	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return "", fmt.Errorf("crawl: encode result: %w", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", fmt.Errorf("crawl: write result: %w", err)
	}
	return path, nil
}

// Load reads a previously saved crawl result.
func Load(path string) (*Result, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("crawl: read result: %w", err)
	}

	var result Result
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("crawl: decode result: %w", err)
	}
	return &result, nil
}
