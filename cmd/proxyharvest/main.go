package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Mohammadrce/ProxyAtlas/internal/cache"
	"github.com/Mohammadrce/ProxyAtlas/internal/config"
	"github.com/Mohammadrce/ProxyAtlas/internal/model"
	"github.com/Mohammadrce/ProxyAtlas/internal/normalize"
	"github.com/Mohammadrce/ProxyAtlas/internal/output"
	"github.com/Mohammadrce/ProxyAtlas/internal/prefilter"
	"github.com/Mohammadrce/ProxyAtlas/internal/source"
)

func main() {
	os.Exit(run())
}

func run() int {
	protocols := flag.String("protocols", "http,https,socks4,socks5", "Comma-separated protocols")
	maxCollect := flag.Int("max-collect", 50000, "Max unique proxies to collect")
	maxPerProtocol := flag.Int("max-per-protocol", 0, "Optional max selected proxies per protocol (0 = unlimited)")
	fetchWorkers := flag.Int("fetch-workers", 64, "Concurrent source fetch workers")
	sourceTimeout := flag.Duration("source-timeout", 12*time.Second, "Source fetch timeout")
	sourceFailThreshold := flag.Int("source-fail-threshold", 3, "Skip source after N consecutive failures")
	sourceCooldown := flag.Duration("source-cooldown", 12*time.Hour, "Cooldown period for failing sources")

	prefilterTimeout := flag.Duration("prefilter-timeout", 1800*time.Millisecond, "Prefilter timeout")
	prefilterWorkers := flag.Int("prefilter-workers", 200, "Concurrent prefilter workers")
	prefilterProfile := flag.String("prefilter-profile", "fast", "Targets profile used in prefilter stage")
	prefilterMinPass := flag.Int("prefilter-min-pass", 1, "Minimum successful prefilter targets")

	cacheDir := flag.String("cache-dir", ".cache", "Cache directory")
	cacheMaxAge := flag.Duration("cache-max-age", 24*time.Hour, "Max age for cache fallback")
	outJSONL := flag.String("out-jsonl", "data/harvest/latest.jsonl", "Output JSONL path")
	outTXT := flag.String("out-txt", "data/harvest/latest.txt", "Output TXT path")
	sourcesFile := flag.String("sources-file", "configs/sources.json", "Sources config path")
	targetsFile := flag.String("targets-file", "configs/targets.json", "Targets config path")
	verbose := flag.Bool("verbose", false, "Verbose logging")

	flag.Parse()
	start := time.Now().UTC()
	ctx := context.Background()

	plist, err := normalize.ParseProtocols(*protocols)
	if err != nil {
		fmt.Printf("[ERROR] %v\n", err)
		return 2
	}
	if *maxCollect < 1 {
		fmt.Println("[ERROR] --max-collect must be > 0")
		return 2
	}
	if *prefilterMinPass < 1 {
		fmt.Println("[ERROR] --prefilter-min-pass must be > 0")
		return 2
	}

	sourceSpecs, err := config.LoadSources(*sourcesFile, plist)
	if err != nil {
		fmt.Printf("[ERROR] %v\n", err)
		return 2
	}
	prefilterTargets, err := config.LoadTargets(*targetsFile, *prefilterProfile)
	if err != nil {
		fmt.Printf("[ERROR] %v\n", err)
		return 2
	}
	if *prefilterMinPass > len(prefilterTargets) {
		fmt.Printf("[ERROR] --prefilter-min-pass (%d) > available prefilter targets (%d)\n", *prefilterMinPass, len(prefilterTargets))
		return 2
	}

	health, err := cache.LoadSourceHealth(*cacheDir)
	if err != nil {
		fmt.Printf("[WARN] cannot read source health cache: %v\n", err)
		health = map[string]model.SourceHealth{}
	}

	results, updatedHealth := source.FetchAll(
		ctx,
		sourceSpecs,
		*fetchWorkers,
		*sourceTimeout,
		health,
		*sourceFailThreshold,
		*sourceCooldown,
	)

	totalSources := len(results)
	successfulSources := 0
	skippedSources := 0
	fetchedLines := 0
	usedCacheFallback := false

	dedupe := map[string]*model.ProxyRecord{}
	now := time.Now().UTC().Format(time.RFC3339)

	for _, res := range results {
		if res.Skipped {
			skippedSources++
			if *verbose {
				fmt.Printf("[INFO] source skipped (cooldown): %s\n", res.Source.URL)
			}
			continue
		}
		if res.Err == nil {
			successfulSources++
		}
		if *verbose {
			if res.Err != nil {
				fmt.Printf("[WARN] source failed: %s (%v)\n", res.Source.URL, res.Err)
			} else {
				fmt.Printf("[INFO] source ok: %s (%d lines)\n", res.Source.URL, len(res.Lines))
			}
		}
		if res.Err != nil {
			continue
		}

		fetchedLines += len(res.Lines)
		for _, line := range res.Lines {
			base := strings.TrimSpace(line)
			if base == "" {
				continue
			}
			if !strings.Contains(base, "://") && res.Source.Protocol == "any" {
				continue
			}
			parsed := normalize.ParseProxyLine(base, res.Source.Protocol)
			if parsed == "" {
				continue
			}
			norm, ok := normalize.NormalizeProxy(parsed)
			if !ok {
				continue
			}

			key := norm.Scheme + "|" + norm.Host + "|" + fmt.Sprintf("%d", norm.Port)
			rec, exists := dedupe[key]
			if !exists {
				rec = &model.ProxyRecord{
					ProxyURL:             norm.ProxyURL,
					Scheme:               norm.Scheme,
					Host:                 norm.Host,
					Port:                 norm.Port,
					Sources:              []string{res.Source.URL},
					SourceHits:           1,
					SourceScore:          0,
					FirstSeenUTC:         now,
					LastSeenUTC:          now,
					PrefilterOK:          false,
					PrefilterLatency:     0,
					PrefilterPassCount:   0,
					PrefilterChecksTotal: 0,
					PrefilterReason:      "not_checked",
				}
				dedupe[key] = rec
				continue
			}
			rec.LastSeenUTC = now
			rec.SourceHits++
			if !contains(rec.Sources, res.Source.URL) {
				rec.Sources = append(rec.Sources, res.Source.URL)
			}
		}
	}

	records := make([]model.ProxyRecord, 0, len(dedupe))
	for _, rec := range dedupe {
		records = append(records, *rec)
	}

	if len(records) == 0 {
		fallback, ok, loadErr := cache.LoadHarvestCache(*cacheDir, *cacheMaxAge)
		if loadErr != nil {
			fmt.Printf("[ERROR] no fresh records and cache failed: %v\n", loadErr)
			return 2
		}
		if ok && len(fallback) > 0 {
			records = fallback
			usedCacheFallback = true
			fmt.Printf("[WARN] using cache fallback (%d records)\n", len(records))
		} else {
			fmt.Println("[ERROR] no proxy records collected and no valid cache")
			return 1
		}
	}

	for i := range records {
		records[i].SourceScore = computeSourceScore(records[i], updatedHealth)
	}

	sort.Slice(records, func(i, j int) bool {
		if records[i].SourceScore == records[j].SourceScore {
			if records[i].SourceHits == records[j].SourceHits {
				return records[i].ProxyURL < records[j].ProxyURL
			}
			return records[i].SourceHits > records[j].SourceHits
		}
		return records[i].SourceScore > records[j].SourceScore
	})

	records = selectRecords(records, *maxCollect, *maxPerProtocol)
	prefilterPass := runPrefilter(ctx, records, prefilterTargets, *prefilterTimeout, *prefilterWorkers, *prefilterMinPass)
	if prefilterPass == 0 {
		fmt.Println("[WARN] prefilter found zero live proxies; keeping top candidates for downstream check")
	}

	if err := output.WriteProxyRecordsJSONL(*outJSONL, records); err != nil {
		fmt.Printf("[ERROR] write jsonl: %v\n", err)
		return 2
	}

	txt := make([]string, 0, len(records))
	seen := make(map[string]struct{}, len(records))
	for _, r := range records {
		if r.PrefilterOK {
			txt = append(txt, r.ProxyURL)
			seen[r.ProxyURL] = struct{}{}
		}
	}
	if len(txt) < 200 {
		for i := 0; i < len(records) && len(txt) < 200; i++ {
			if _, ok := seen[records[i].ProxyURL]; ok {
				continue
			}
			txt = append(txt, records[i].ProxyURL)
			seen[records[i].ProxyURL] = struct{}{}
		}
	}
	if err := output.WriteProxyTXT(*outTXT, txt); err != nil {
		fmt.Printf("[ERROR] write txt: %v\n", err)
		return 2
	}

	if err := cache.SaveHarvestCache(*cacheDir, records); err != nil {
		fmt.Printf("[WARN] save cache failed: %v\n", err)
	}
	if err := cache.SaveSourceHealth(*cacheDir, updatedHealth); err != nil {
		fmt.Printf("[WARN] save source health failed: %v\n", err)
	}

	report := model.HarvestReport{
		StartedAtUTC:      start.Format(time.RFC3339),
		FinishedAtUTC:     time.Now().UTC().Format(time.RFC3339),
		DurationSeconds:   time.Since(start).Seconds(),
		TotalSources:      totalSources,
		SuccessfulSources: successfulSources,
		FetchedLines:      fetchedLines,
		UniqueProxies:     len(records),
		PrefilterPassed:   prefilterPass,
		UsedCacheFallback: usedCacheFallback,
		ProtocolCounts:    protocolCounts(records),
		SourceHealth:      updatedHealth,
	}
	reportPath := strings.Replace(*outJSONL, "latest.jsonl", "report.json", 1)
	_ = output.WriteReportJSON(reportPath, report)

	fmt.Printf("[INFO] done: sources=%d/%d skipped=%d lines=%d unique=%d prefilter=%d\n", successfulSources, totalSources, skippedSources, fetchedLines, len(records), prefilterPass)
	fmt.Printf("[INFO] outputs: %s , %s\n", *outJSONL, *outTXT)
	return 0
}

func runPrefilter(
	ctx context.Context,
	records []model.ProxyRecord,
	targets []model.Target,
	timeout time.Duration,
	workers int,
	minPass int,
) int {
	if workers < 1 {
		workers = 1
	}
	if workers > len(records) && len(records) > 0 {
		workers = len(records)
	}

	idxCh := make(chan int, workers*2)
	var wg sync.WaitGroup

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range idxCh {
				res := prefilter.Check(ctx, records[idx].ProxyURL, targets, timeout, minPass)
				records[idx].PrefilterOK = res.OK
				records[idx].PrefilterLatency = res.LatencyMS
				records[idx].PrefilterPassCount = res.PassCount
				records[idx].PrefilterChecksTotal = res.ChecksTotal
				records[idx].PrefilterReason = res.Reason
			}
		}()
	}

	for i := range records {
		idxCh <- i
	}
	close(idxCh)
	wg.Wait()

	passed := 0
	for _, rec := range records {
		if rec.PrefilterOK {
			passed++
		}
	}
	return passed
}

func selectRecords(records []model.ProxyRecord, maxCollect, maxPerProtocol int) []model.ProxyRecord {
	if maxCollect < 1 {
		maxCollect = len(records)
	}
	if maxPerProtocol <= 0 {
		if len(records) > maxCollect {
			return records[:maxCollect]
		}
		return records
	}

	selected := make([]model.ProxyRecord, 0, minInt(maxCollect, len(records)))
	perProto := map[string]int{}
	for _, rec := range records {
		if len(selected) >= maxCollect {
			break
		}
		if perProto[rec.Scheme] >= maxPerProtocol {
			continue
		}
		selected = append(selected, rec)
		perProto[rec.Scheme]++
	}
	return selected
}

func computeSourceScore(rec model.ProxyRecord, sourceHealth map[string]model.SourceHealth) float64 {
	if len(rec.Sources) == 0 {
		return minFloat(1, float64(rec.SourceHits)/5)
	}
	sum := 0.0
	count := 0
	for _, src := range rec.Sources {
		h, ok := sourceHealth[src]
		if !ok {
			continue
		}
		sum += h.Weight
		count++
	}
	if count == 0 {
		return minFloat(1, float64(rec.SourceHits)/5)
	}
	return round2(sum / float64(count))
}

func protocolCounts(records []model.ProxyRecord) map[string]int {
	m := map[string]int{}
	for _, r := range records {
		m[r.Scheme]++
	}
	return m
}

func contains(items []string, x string) bool {
	for _, it := range items {
		if it == x {
			return true
		}
	}
	return false
}

func round2(v float64) float64 {
	return float64(int(v*100+0.5)) / 100
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func minFloat(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}
