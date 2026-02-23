package scoring

import "math"

type Input struct {
	PassCount    int
	ChecksTotal  int
	Stable       bool
	AvgLatencyMS float64
	MaxLatencyMS float64
	SourceHits   int
	SourceWeight float64
	Anonymous    bool
}

func Score(in Input) float64 {
	passRatio := 0.0
	if in.ChecksTotal > 0 {
		passRatio = float64(in.PassCount) / float64(in.ChecksTotal)
	}
	stability := 0.0
	if in.Stable {
		stability = 1
	}
	latComp := 0.0
	if in.MaxLatencyMS > 0 {
		latComp = 1 - (in.AvgLatencyMS / in.MaxLatencyMS)
	}
	if latComp < 0 {
		latComp = 0
	}
	if latComp > 1 {
		latComp = 1
	}

	sourceComp := in.SourceWeight
	if sourceComp <= 0 {
		sourceComp = math.Min(1, float64(in.SourceHits)/5.0)
	}
	if sourceComp < 0 {
		sourceComp = 0
	}
	if sourceComp > 1 {
		sourceComp = 1
	}

	score := 45*passRatio + 20*stability + 20*latComp + 15*sourceComp
	if !in.Anonymous {
		score -= 15
	}
	if score < 0 {
		return 0
	}
	if score > 100 {
		return 100
	}
	return score
}

func Tier(score float64) string {
	switch {
	case score >= 85:
		return "A"
	case score >= 70:
		return "B"
	case score >= 55:
		return "C"
	default:
		return "Reject"
	}
}
