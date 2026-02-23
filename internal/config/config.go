package config

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Mohammadrce/ProxyAtlas/internal/model"
)

const (
	ProviderRawText = "raw_text"
	ProviderJSONAPI = "json_api"
)

type SourcesFile struct {
	Protocols map[string][]string `json:"protocols"`
	APIs      []APISource         `json:"apis"`
}

type APISource struct {
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	URL      string `json:"url"`
	Provider string `json:"provider"`
}

type TargetsFile struct {
	Profiles map[string][]model.Target `json:"profiles"`
}

func LoadSources(path string, protocols []string) ([]model.SourceSpec, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read sources file: %w", err)
	}
	b = stripUTF8BOM(b)
	var cfg SourcesFile
	if err := json.Unmarshal(b, &cfg); err != nil {
		return nil, fmt.Errorf("parse sources file: %w", err)
	}

	allowed := map[string]struct{}{}
	for _, p := range protocols {
		allowed[strings.ToLower(strings.TrimSpace(p))] = struct{}{}
	}

	specs := make([]model.SourceSpec, 0, 64)
	for proto, urls := range cfg.Protocols {
		p := strings.ToLower(strings.TrimSpace(proto))
		if _, ok := allowed[p]; !ok {
			continue
		}
		for i, rawURL := range urls {
			sourceURL := strings.TrimSpace(rawURL)
			if sourceURL == "" {
				continue
			}
			specs = append(specs, model.SourceSpec{
				Name:     defaultSourceName(fmt.Sprintf("%s_raw_%d", p, i+1), sourceURL),
				Protocol: p,
				URL:      sourceURL,
				Provider: ProviderRawText,
			})
		}
	}

	for i, api := range cfg.APIs {
		p := strings.ToLower(strings.TrimSpace(api.Protocol))
		if p != "any" {
			if _, ok := allowed[p]; !ok {
				continue
			}
		}
		sourceURL := strings.TrimSpace(api.URL)
		if sourceURL == "" {
			continue
		}
		provider := strings.ToLower(strings.TrimSpace(api.Provider))
		if provider == "" {
			provider = ProviderRawText
		}
		if provider != ProviderRawText && provider != ProviderJSONAPI {
			continue
		}
		name := strings.TrimSpace(api.Name)
		if name == "" {
			name = defaultSourceName(fmt.Sprintf("api_%d", i+1), sourceURL)
		}
		specs = append(specs, model.SourceSpec{
			Name:     name,
			Protocol: p,
			URL:      sourceURL,
			Provider: provider,
		})
	}

	dedup := make(map[string]model.SourceSpec, len(specs))
	for _, spec := range specs {
		key := spec.Protocol + "|" + spec.Provider + "|" + spec.URL
		if _, ok := dedup[key]; ok {
			continue
		}
		dedup[key] = spec
	}

	out := make([]model.SourceSpec, 0, len(dedup))
	for _, spec := range dedup {
		out = append(out, spec)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Protocol == out[j].Protocol {
			if out[i].Provider == out[j].Provider {
				return out[i].URL < out[j].URL
			}
			return out[i].Provider < out[j].Provider
		}
		return out[i].Protocol < out[j].Protocol
	})
	return out, nil
}

func LoadTargets(path, profile string) ([]model.Target, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read targets file: %w", err)
	}
	b = stripUTF8BOM(b)
	var cfg TargetsFile
	if err := json.Unmarshal(b, &cfg); err != nil {
		return nil, fmt.Errorf("parse targets file: %w", err)
	}
	targets, ok := cfg.Profiles[profile]
	if !ok {
		available := make([]string, 0, len(cfg.Profiles))
		for k := range cfg.Profiles {
			available = append(available, k)
		}
		return nil, fmt.Errorf("targets profile %q not found (available: %v)", profile, available)
	}
	if len(targets) == 0 {
		return nil, fmt.Errorf("targets profile %q has no targets", profile)
	}
	for i := range targets {
		targets[i].Kind = strings.ToLower(strings.TrimSpace(targets[i].Kind))
		if targets[i].Kind == "" {
			targets[i].Kind = "text"
		}
	}
	return targets, nil
}

func EnsureParentDir(path string) error {
	dir := filepath.Dir(path)
	if dir == "." || dir == "" {
		return nil
	}
	return os.MkdirAll(dir, 0o755)
}

func stripUTF8BOM(b []byte) []byte {
	if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		return b[3:]
	}
	return b
}

func defaultSourceName(prefix, sourceURL string) string {
	u, err := url.Parse(sourceURL)
	if err != nil || u.Host == "" {
		return prefix
	}
	host := strings.ToLower(strings.TrimSpace(u.Host))
	host = strings.ReplaceAll(host, ".", "_")
	host = strings.ReplaceAll(host, ":", "_")
	return prefix + "_" + host
}
