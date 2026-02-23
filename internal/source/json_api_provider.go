package source

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/Mohammadrce/ProxyAtlas/internal/model"
)

func fetchJSONAPI(ctx context.Context, client *http.Client, spec model.SourceSpec) ([]string, error) {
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

	body, err := io.ReadAll(io.LimitReader(resp.Body, 20*1024*1024))
	if err != nil {
		return nil, err
	}

	var root any
	if err := json.Unmarshal(body, &root); err != nil {
		return nil, fmt.Errorf("parse json: %w", err)
	}

	records := extractRecordList(root)
	if len(records) == 0 {
		return nil, nil
	}

	lines := make([]string, 0, len(records))
	for _, item := range records {
		ip := firstString(item, "ip", "host", "proxy", "ipAddress")
		port := firstPort(item, "port")
		if ip == "" || port == 0 {
			continue
		}
		protocols := extractProtocols(item)
		if len(protocols) == 0 {
			if spec.Protocol != "" && spec.Protocol != "any" {
				protocols = []string{spec.Protocol}
			}
		}
		if len(protocols) == 0 {
			continue
		}

		for _, proto := range protocols {
			proto = normalizeProtocol(proto)
			if !isSupportedProtocol(proto) {
				continue
			}
			if spec.Protocol != "" && spec.Protocol != "any" && proto != spec.Protocol {
				continue
			}
			lines = append(lines, fmt.Sprintf("%s://%s:%d", proto, ip, port))
		}
	}

	lines = dedupeStrings(lines)
	sort.Strings(lines)
	return lines, nil
}

func extractRecordList(root any) []map[string]any {
	switch t := root.(type) {
	case []any:
		return mapsFromAnySlice(t)
	case map[string]any:
		for _, key := range []string{"data", "results", "items", "proxies", "list"} {
			v, ok := t[key]
			if !ok {
				continue
			}
			if arr, ok := v.([]any); ok {
				return mapsFromAnySlice(arr)
			}
		}
	}
	return nil
}

func mapsFromAnySlice(items []any) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		out = append(out, m)
	}
	return out
}

func firstString(m map[string]any, keys ...string) string {
	for _, key := range keys {
		v, ok := m[key]
		if !ok || v == nil {
			continue
		}
		switch t := v.(type) {
		case string:
			s := strings.TrimSpace(t)
			if s != "" {
				return s
			}
		}
	}
	return ""
}

func firstPort(m map[string]any, keys ...string) int {
	for _, key := range keys {
		v, ok := m[key]
		if !ok || v == nil {
			continue
		}
		switch t := v.(type) {
		case float64:
			p := int(t)
			if p >= 1 && p <= 65535 {
				return p
			}
		case string:
			p, err := strconv.Atoi(strings.TrimSpace(t))
			if err == nil && p >= 1 && p <= 65535 {
				return p
			}
		}
	}
	return 0
}

func extractProtocols(m map[string]any) []string {
	var out []string
	if raw, ok := m["protocols"]; ok {
		switch t := raw.(type) {
		case []any:
			for _, item := range t {
				if s, ok := item.(string); ok {
					out = append(out, s)
				}
			}
		case []string:
			out = append(out, t...)
		case string:
			out = append(out, t)
		}
	}
	if raw, ok := m["protocol"]; ok {
		if s, ok := raw.(string); ok {
			out = append(out, s)
		}
	}
	return dedupeStrings(out)
}

func normalizeProtocol(protocol string) string {
	p := strings.ToLower(strings.TrimSpace(protocol))
	switch p {
	case "http", "https", "socks4", "socks5":
		return p
	case "socks":
		return "socks5"
	default:
		return p
	}
}

func isSupportedProtocol(protocol string) bool {
	switch protocol {
	case "http", "https", "socks4", "socks5":
		return true
	default:
		return false
	}
}

func dedupeStrings(items []string) []string {
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	return out
}
