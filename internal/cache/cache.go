package cache

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/Mohammadrce/ProxyAtlas/internal/model"
	"github.com/Mohammadrce/ProxyAtlas/internal/output"
)

const (
	harvestCacheName = "harvest_cache.jsonl"
	sourceHealthName = "source_health.json"
)

func HarvestCachePath(cacheDir string) string {
	return filepath.Join(cacheDir, harvestCacheName)
}

func SourceHealthPath(cacheDir string) string {
	return filepath.Join(cacheDir, sourceHealthName)
}

func LoadHarvestCache(cacheDir string, maxAge time.Duration) ([]model.ProxyRecord, bool, error) {
	path := HarvestCachePath(cacheDir)
	st, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("stat cache: %w", err)
	}
	if maxAge > 0 && time.Since(st.ModTime()) > maxAge {
		return nil, false, nil
	}
	records, err := output.ReadProxyRecordsJSONL(path)
	if err != nil {
		return nil, false, err
	}
	return records, true, nil
}

func SaveHarvestCache(cacheDir string, records []model.ProxyRecord) error {
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return fmt.Errorf("mkdir cache: %w", err)
	}
	return output.WriteProxyRecordsJSONL(HarvestCachePath(cacheDir), records)
}

func LoadSourceHealth(cacheDir string) (map[string]model.SourceHealth, error) {
	path := SourceHealthPath(cacheDir)
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]model.SourceHealth{}, nil
		}
		return nil, fmt.Errorf("read source health: %w", err)
	}
	m := map[string]model.SourceHealth{}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("parse source health: %w", err)
	}
	return m, nil
}

func SaveSourceHealth(cacheDir string, health map[string]model.SourceHealth) error {
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return fmt.Errorf("mkdir cache: %w", err)
	}
	path := SourceHealthPath(cacheDir)
	b, err := json.MarshalIndent(health, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal source health: %w", err)
	}
	b = append(b, '\n')
	if err := os.WriteFile(path, b, 0o644); err != nil {
		return fmt.Errorf("write source health: %w", err)
	}
	return nil
}
