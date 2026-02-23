package source

import (
	"testing"
	"time"

	"github.com/Mohammadrce/ProxyAtlas/internal/model"
)

func TestExtractRecordList(t *testing.T) {
	root := map[string]any{
		"data": []any{
			map[string]any{
				"ip":        "1.2.3.4",
				"port":      "8080",
				"protocols": []any{"http", "https"},
			},
		},
	}

	records := extractRecordList(root)
	if len(records) != 1 {
		t.Fatalf("expected 1 record, got %d", len(records))
	}
	protos := extractProtocols(records[0])
	if len(protos) != 2 {
		t.Fatalf("expected 2 protocols, got %d", len(protos))
	}
}

func TestShouldSkipForCooldown(t *testing.T) {
	spec := model.SourceSpec{
		Name:     "x",
		Protocol: "http",
		URL:      "https://example.com/proxies.txt",
		Provider: "raw_text",
	}
	now := time.Now().UTC()
	health := map[string]model.SourceHealth{
		spec.URL: {
			ConsecutiveFailures: 3,
			UpdatedAtUTC:        now.Add(-2 * time.Hour).Format(time.RFC3339),
		},
	}

	if !shouldSkipForCooldown(spec, health, 3, 6*time.Hour, now) {
		t.Fatalf("expected source to be skipped due cooldown")
	}
	if shouldSkipForCooldown(spec, health, 5, 6*time.Hour, now) {
		t.Fatalf("did not expect skip when threshold is higher")
	}
}
