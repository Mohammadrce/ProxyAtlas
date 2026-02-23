package scoring

import "testing"

func TestScoreAndTier(t *testing.T) {
	s := Score(Input{
		PassCount:    3,
		ChecksTotal:  3,
		Stable:       true,
		AvgLatencyMS: 500,
		MaxLatencyMS: 4500,
		SourceHits:   4,
		Anonymous:    true,
	})
	if s < 70 {
		t.Fatalf("expected high score, got %.2f", s)
	}
	if tier := Tier(s); tier == "Reject" {
		t.Fatalf("expected non-reject tier, got %s", tier)
	}

	low := Score(Input{
		PassCount:    0,
		ChecksTotal:  3,
		Stable:       false,
		AvgLatencyMS: 12000,
		MaxLatencyMS: 4500,
		SourceHits:   1,
		Anonymous:    false,
	})
	if Tier(low) != "Reject" {
		t.Fatalf("expected Reject tier for low score %.2f", low)
	}
}
