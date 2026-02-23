package source

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Mohammadrce/ProxyAtlas/internal/model"
)

type Result struct {
	Source     model.SourceSpec
	Lines      []string
	Err        error
	Latency    time.Duration
	Skipped    bool
	SkipReason string
}

func FetchAll(
	ctx context.Context,
	sources []model.SourceSpec,
	workers int,
	timeout time.Duration,
	health map[string]model.SourceHealth,
	failThreshold int,
	cooldown time.Duration,
) ([]Result, map[string]model.SourceHealth) {
	now := time.Now().UTC()
	pending := make([]model.SourceSpec, 0, len(sources))
	allResults := make([]Result, 0, len(sources))

	for _, spec := range sources {
		if shouldSkipForCooldown(spec, health, failThreshold, cooldown, now) {
			allResults = append(allResults, Result{
				Source:     spec,
				Skipped:    true,
				SkipReason: "cooldown",
			})
			continue
		}
		pending = append(pending, spec)
	}

	if len(pending) == 0 {
		return allResults, health
	}

	if workers < 1 {
		workers = 1
	}
	if workers > len(pending) {
		workers = len(pending)
	}

	client := &http.Client{Timeout: timeout}
	jobs := make(chan model.SourceSpec, len(pending))
	results := make(chan Result, len(pending))
	var wg sync.WaitGroup

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for spec := range jobs {
				start := time.Now()
				lines, err := fetchWithProvider(ctx, client, spec)
				results <- Result{
					Source:  spec,
					Lines:   lines,
					Err:     err,
					Latency: time.Since(start),
				}
			}
		}()
	}

	for _, spec := range pending {
		jobs <- spec
	}
	close(jobs)

	go func() {
		wg.Wait()
		close(results)
	}()

	if health == nil {
		health = map[string]model.SourceHealth{}
	}

	for res := range results {
		allResults = append(allResults, res)
		h := health[res.Source.URL]
		h.SourceURL = res.Source.URL
		h.SourceName = res.Source.Name
		h.Provider = res.Source.Provider
		if res.Skipped {
			health[res.Source.URL] = h
			continue
		}
		h.Attempts++
		if res.Err == nil {
			h.SuccessfulFetchCount++
			h.ConsecutiveFailures = 0
			h.LastSuccessUTC = now.Format(time.RFC3339)
		} else {
			h.ConsecutiveFailures++
		}
		h.SuccessRate = safeRatio(float64(h.SuccessfulFetchCount), float64(h.Attempts))
		ms := float64(res.Latency.Milliseconds())
		if h.AvgFetchMS <= 0 {
			h.AvgFetchMS = ms
		} else {
			h.AvgFetchMS = (h.AvgFetchMS*0.8 + ms*0.2)
		}
		h.Weight = sourceWeight(h.SuccessRate, h.ConsecutiveFailures)
		h.UpdatedAtUTC = now.Format(time.RFC3339)
		health[res.Source.URL] = h
	}

	return allResults, health
}

func sourceWeight(successRate float64, failures int) float64 {
	penalty := 1.0 / (1.0 + float64(failures)*0.35)
	w := successRate * penalty
	if w < 0 {
		return 0
	}
	if w > 1 {
		return 1
	}
	return w
}

func safeRatio(a, b float64) float64 {
	if b <= 0 {
		return 0
	}
	return a / b
}

func shouldSkipForCooldown(
	spec model.SourceSpec,
	health map[string]model.SourceHealth,
	failThreshold int,
	cooldown time.Duration,
	now time.Time,
) bool {
	if failThreshold < 1 || cooldown <= 0 {
		return false
	}
	h, ok := health[spec.URL]
	if !ok {
		return false
	}
	if h.ConsecutiveFailures < failThreshold {
		return false
	}
	if strings.TrimSpace(h.UpdatedAtUTC) == "" {
		return false
	}
	lastUpdate, err := time.Parse(time.RFC3339, h.UpdatedAtUTC)
	if err != nil {
		return false
	}
	return now.Sub(lastUpdate) < cooldown
}
