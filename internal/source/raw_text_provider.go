package source

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/Mohammadrce/ProxyAtlas/internal/config"
	"github.com/Mohammadrce/ProxyAtlas/internal/model"
)

func fetchWithProvider(ctx context.Context, client *http.Client, spec model.SourceSpec) ([]string, error) {
	switch strings.ToLower(strings.TrimSpace(spec.Provider)) {
	case "", config.ProviderRawText:
		return fetchRawText(ctx, client, spec)
	case config.ProviderJSONAPI:
		return fetchJSONAPI(ctx, client, spec)
	default:
		return fetchRawText(ctx, client, spec)
	}
}

func fetchRawText(ctx context.Context, client *http.Client, spec model.SourceSpec) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, spec.URL, nil)
	if err != nil {
		return nil, fmt.Errorf("new request: %w", err)
	}
	req.Header.Set("User-Agent", "ProxyAtlas/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 50*1024*1024))
	if err != nil {
		return nil, err
	}
	text := strings.ReplaceAll(string(body), "\r\n", "\n")
	return strings.Split(text, "\n"), nil
}
