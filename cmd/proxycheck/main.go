package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/Mohammadrce/ProxyAtlas/internal/checker"
	"github.com/Mohammadrce/ProxyAtlas/internal/config"
	"github.com/Mohammadrce/ProxyAtlas/internal/model"
	"github.com/Mohammadrce/ProxyAtlas/internal/normalize"
	"github.com/Mohammadrce/ProxyAtlas/internal/output"
)

func main() {
	os.Exit(run())
}

func run() int {
	inJSONL := flag.String("in-jsonl", "data/harvest/latest.jsonl", "Input harvest JSONL")
	inTXT := flag.String("in-txt", "data/harvest/latest.txt", "Input proxy TXT")
	workers := flag.Int("workers", 300, "Validation workers")
	maxEval := flag.Int("max-eval", 2000, "Maximum proxies to evaluate")
	connectTimeout := flag.Duration("connect-timeout", 1800*time.Millisecond, "Connect timeout")
	requestTimeout := flag.Duration("request-timeout", 4500*time.Millisecond, "Request timeout")
	minPass := flag.Int("min-pass", 2, "Minimum successful targets")
	maxLatency := flag.Duration("max-latency", 4500*time.Millisecond, "Maximum average latency")
	stabilityRetries := flag.Int("stability-retries", 2, "Additional stability retries")
	stabilityGap := flag.Duration("stability-gap", 2*time.Second, "Gap between stability retries")
	targetsProfile := flag.String("targets-profile", "resilient", "Target profile")
	targetsFile := flag.String("targets-file", "configs/targets.json", "Targets config path")

	mode := flag.String("mode", "strict", "Check mode: strict|adaptive")
	adaptiveMinPass := flag.Int("adaptive-min-pass", 1, "Adaptive mode minimum pass")
	adaptiveMaxLatency := flag.Duration("adaptive-max-latency", 12*time.Second, "Adaptive mode max latency")
	adaptiveNoStability := flag.Bool("adaptive-no-stability", true, "Disable stability retries in adaptive mode")
	adaptiveOutTXT := flag.String("adaptive-out-txt", "data/check/healthy_adaptive.txt", "Adaptive healthy output TXT")
	adaptiveOutReport := flag.String("adaptive-out-report", "data/check/report_adaptive.json", "Adaptive report JSON")
	adaptiveOutJSONL := flag.String("adaptive-out-jsonl", "data/check/latest_adaptive.jsonl", "Adaptive output JSONL")

	outJSONL := flag.String("out-jsonl", "data/check/latest.jsonl", "Output strict check JSONL")
	outTXT := flag.String("out-txt", "data/check/healthy.txt", "Output strict healthy TXT")
	outReport := flag.String("out-report", "data/check/report.json", "Output strict report JSON")
	verbose := flag.Bool("verbose", false, "Verbose logging")

	flag.Parse()

	if *workers < 1 || *minPass < 1 {
		fmt.Println("[ERROR] --workers and --min-pass must be > 0")
		return 2
	}
	if *maxEval < 1 {
		fmt.Println("[ERROR] --max-eval must be > 0")
		return 2
	}

	selectedMode := strings.ToLower(strings.TrimSpace(*mode))
	if selectedMode != "strict" && selectedMode != "adaptive" {
		fmt.Println("[ERROR] --mode must be strict or adaptive")
		return 2
	}

	start := time.Now().UTC()
	ctx := context.Background()
	targets, err := config.LoadTargets(*targetsFile, *targetsProfile)
	if err != nil {
		fmt.Printf("[ERROR] %v\n", err)
		return 2
	}
	if *minPass > len(targets) {
		fmt.Printf("[ERROR] --min-pass (%d) > available targets (%d)\n", *minPass, len(targets))
		return 2
	}

	_, tasks, err := loadTasks(*inJSONL, *inTXT)
	if err != nil {
		fmt.Printf("[ERROR] %v\n", err)
		return 2
	}
	if len(tasks) == 0 {
		fmt.Println("[ERROR] no proxies found in input")
		return 1
	}

	sort.Slice(tasks, func(i, j int) bool {
		if tasks[i].SourceScore == tasks[j].SourceScore {
			if tasks[i].SourceHits == tasks[j].SourceHits {
				return tasks[i].ProxyURL < tasks[j].ProxyURL
			}
			return tasks[i].SourceHits > tasks[j].SourceHits
		}
		return tasks[i].SourceScore > tasks[j].SourceScore
	})
	if len(tasks) > *maxEval {
		tasks = tasks[:*maxEval]
	}

	localIP := detectLocalIP(ctx, targets, *requestTimeout)
	if *verbose {
		if localIP == "" {
			fmt.Println("[WARN] local public ip could not be detected; anonymity check will use leak+exit-ip only")
		} else {
			fmt.Printf("[INFO] local public ip: %s\n", localIP)
		}
	}

	strictResults := checker.Evaluate(ctx, tasks, checker.Options{
		Workers:          *workers,
		ConnectTimeout:   *connectTimeout,
		RequestTimeout:   *requestTimeout,
		MinPass:          *minPass,
		MaxLatency:       *maxLatency,
		StabilityRetries: *stabilityRetries,
		StabilityGap:     *stabilityGap,
		Verbose:          *verbose,
		Targets:          targets,
		LocalIP:          localIP,
		Mode:             "strict",
	})
	sortResults(strictResults)

	if err := output.WriteCheckRecordsJSONL(*outJSONL, strictResults); err != nil {
		fmt.Printf("[ERROR] write strict jsonl: %v\n", err)
		return 2
	}

	strictSummary := summarizeResults(strictResults)
	if err := output.WriteProxyTXT(*outTXT, strictSummary.healthy); err != nil {
		fmt.Printf("[ERROR] write strict healthy txt: %v\n", err)
		return 2
	}

	adaptiveTriggered := selectedMode == "adaptive" || len(strictSummary.healthy) == 0
	adaptiveHealthyCount := 0
	if adaptiveTriggered {
		adaptiveTasks := buildAdaptiveTasks(tasks, strictResults, *maxEval)
		adaptRetries := *stabilityRetries
		if *adaptiveNoStability {
			adaptRetries = 0
		}
		adaptiveResults := checker.Evaluate(ctx, adaptiveTasks, checker.Options{
			Workers:          *workers,
			ConnectTimeout:   *connectTimeout,
			RequestTimeout:   *requestTimeout,
			MinPass:          *adaptiveMinPass,
			MaxLatency:       *adaptiveMaxLatency,
			StabilityRetries: adaptRetries,
			StabilityGap:     *stabilityGap,
			Verbose:          *verbose,
			Targets:          targets,
			LocalIP:          localIP,
			Mode:             "adaptive",
		})
		sortResults(adaptiveResults)
		adaptiveSummary := summarizeResults(adaptiveResults)
		adaptiveHealthyCount = len(adaptiveSummary.healthy)

		if err := output.WriteCheckRecordsJSONL(*adaptiveOutJSONL, adaptiveResults); err != nil {
			fmt.Printf("[ERROR] write adaptive jsonl: %v\n", err)
			return 2
		}
		if err := output.WriteProxyTXT(*adaptiveOutTXT, adaptiveSummary.healthy); err != nil {
			fmt.Printf("[ERROR] write adaptive healthy txt: %v\n", err)
			return 2
		}
		adaptiveReport := model.CheckReport{
			StartedAtUTC:         start.Format(time.RFC3339),
			FinishedAtUTC:        time.Now().UTC().Format(time.RFC3339),
			DurationSeconds:      time.Since(start).Seconds(),
			Mode:                 "adaptive",
			AdaptiveTriggered:    true,
			InputCount:           len(adaptiveTasks),
			EvaluatedCount:       len(adaptiveResults),
			HealthyCount:         len(adaptiveSummary.healthy),
			RejectedCount:        len(adaptiveResults) - len(adaptiveSummary.healthy),
			StrictHealthyCount:   len(strictSummary.healthy),
			AdaptiveHealthyCount: len(adaptiveSummary.healthy),
			StatusBreakdown:      adaptiveSummary.status,
			ReasonsBreakdown:     adaptiveSummary.reasons,
			TierBreakdown:        adaptiveSummary.tiers,
			ProtocolBreakdown:    adaptiveSummary.protocols,
			LocalIP:              localIP,
		}
		if err := output.WriteReportJSON(*adaptiveOutReport, adaptiveReport); err != nil {
			fmt.Printf("[ERROR] write adaptive report: %v\n", err)
			return 2
		}
	}

	strictReport := model.CheckReport{
		StartedAtUTC:         start.Format(time.RFC3339),
		FinishedAtUTC:        time.Now().UTC().Format(time.RFC3339),
		DurationSeconds:      time.Since(start).Seconds(),
		Mode:                 selectedMode,
		AdaptiveTriggered:    adaptiveTriggered,
		InputCount:           len(tasks),
		EvaluatedCount:       len(strictResults),
		HealthyCount:         len(strictSummary.healthy),
		RejectedCount:        len(strictResults) - len(strictSummary.healthy),
		StrictHealthyCount:   len(strictSummary.healthy),
		AdaptiveHealthyCount: adaptiveHealthyCount,
		StatusBreakdown:      strictSummary.status,
		ReasonsBreakdown:     strictSummary.reasons,
		TierBreakdown:        strictSummary.tiers,
		ProtocolBreakdown:    strictSummary.protocols,
		LocalIP:              localIP,
	}
	if err := output.WriteReportJSON(*outReport, strictReport); err != nil {
		fmt.Printf("[ERROR] write strict report: %v\n", err)
		return 2
	}

	fmt.Printf("[INFO] strict checked=%d healthy=%d rejected=%d adaptive_triggered=%v adaptive_healthy=%d\n", len(strictResults), len(strictSummary.healthy), len(strictResults)-len(strictSummary.healthy), adaptiveTriggered, adaptiveHealthyCount)
	fmt.Printf("[INFO] strict outputs: %s , %s , %s\n", *outJSONL, *outTXT, *outReport)
	if adaptiveTriggered {
		fmt.Printf("[INFO] adaptive outputs: %s , %s , %s\n", *adaptiveOutJSONL, *adaptiveOutTXT, *adaptiveOutReport)
	}

	if len(strictSummary.healthy) > 0 || adaptiveHealthyCount > 0 {
		return 0
	}
	return 1
}

func detectLocalIP(ctx context.Context, targets []model.Target, timeout time.Duration) string {
	for _, t := range targets {
		if t.Kind != "ip" {
			continue
		}
		if ip := checker.DetectLocalIP(ctx, t, timeout); ip != "" {
			return ip
		}
	}
	for _, t := range targets {
		if ip := checker.DetectLocalIP(ctx, t, timeout); ip != "" {
			return ip
		}
	}
	return ""
}

func loadTasks(inJSONL, inTXT string) ([]model.ProxyRecord, []checker.Task, error) {
	const minPrefilterCandidates = 50

	records := make([]model.ProxyRecord, 0, 4096)
	if st, err := os.Stat(inJSONL); err == nil && st.Size() > 0 {
		recs, err := output.ReadProxyRecordsJSONL(inJSONL)
		if err != nil {
			return nil, nil, err
		}
		records = recs
	}

	tasks := make([]checker.Task, 0, len(records))
	seen := map[string]struct{}{}
	for _, r := range records {
		if r.ProxyURL == "" || !r.PrefilterOK {
			continue
		}
		if _, ok := seen[r.ProxyURL]; ok {
			continue
		}
		seen[r.ProxyURL] = struct{}{}
		tasks = append(tasks, checker.Task{
			ProxyURL:    r.ProxyURL,
			SourceHits:  r.SourceHits,
			Scheme:      r.Scheme,
			SourceScore: r.SourceScore,
		})
	}

	if len(tasks) >= minPrefilterCandidates {
		return records, tasks, nil
	}

	list, err := output.ReadProxyTXT(inTXT)
	if err != nil {
		return nil, nil, err
	}
	for _, p := range list {
		norm, ok := normalize.NormalizeProxy(strings.TrimSpace(p))
		if !ok {
			continue
		}
		if _, ok := seen[norm.ProxyURL]; ok {
			continue
		}
		seen[norm.ProxyURL] = struct{}{}
		tasks = append(tasks, checker.Task{ProxyURL: norm.ProxyURL, SourceHits: 1, Scheme: norm.Scheme, SourceScore: 0.2})
		records = append(records, model.ProxyRecord{
			ProxyURL:             norm.ProxyURL,
			Scheme:               norm.Scheme,
			Host:                 norm.Host,
			Port:                 norm.Port,
			Sources:              nil,
			SourceHits:           1,
			SourceScore:          0.2,
			FirstSeenUTC:         "",
			LastSeenUTC:          "",
			PrefilterOK:          len(tasks) <= minPrefilterCandidates,
			PrefilterLatency:     0,
			PrefilterPassCount:   0,
			PrefilterChecksTotal: 0,
			PrefilterReason:      "fallback_txt",
		})
	}
	return records, tasks, nil
}

type summary struct {
	healthy   []string
	status    map[string]int
	reasons   map[string]int
	tiers     map[string]int
	protocols map[string]int
}

func summarizeResults(results []model.CheckRecord) summary {
	s := summary{
		healthy:   make([]string, 0, len(results)),
		status:    map[string]int{},
		reasons:   map[string]int{},
		tiers:     map[string]int{},
		protocols: map[string]int{},
	}
	for _, r := range results {
		s.status[r.Status]++
		s.tiers[r.Tier]++
		s.reasons[r.StatusReason]++
		s.protocols[proxyScheme(r.ProxyURL)]++
		if r.Status == "healthy" {
			s.healthy = append(s.healthy, r.ProxyURL)
		}
	}
	return s
}

func buildAdaptiveTasks(base []checker.Task, strictResults []model.CheckRecord, maxEval int) []checker.Task {
	if maxEval < 1 {
		maxEval = len(base)
	}
	baseByProxy := make(map[string]checker.Task, len(base))
	for _, t := range base {
		baseByProxy[t.ProxyURL] = t
	}

	rejected := make([]model.CheckRecord, 0, len(strictResults))
	for _, r := range strictResults {
		if r.Status == "healthy" {
			continue
		}
		rejected = append(rejected, r)
	}
	sort.Slice(rejected, func(i, j int) bool {
		if rejected[i].Score == rejected[j].Score {
			return rejected[i].ProxyURL < rejected[j].ProxyURL
		}
		return rejected[i].Score > rejected[j].Score
	})

	adaptive := make([]checker.Task, 0, minInt(len(rejected), maxEval))
	for _, r := range rejected {
		if len(adaptive) >= maxEval {
			break
		}
		t, ok := baseByProxy[r.ProxyURL]
		if !ok {
			continue
		}
		adaptive = append(adaptive, t)
	}

	if len(adaptive) == 0 {
		if len(base) > maxEval {
			return base[:maxEval]
		}
		return base
	}
	return adaptive
}

func sortResults(results []model.CheckRecord) {
	sort.Slice(results, func(i, j int) bool {
		if results[i].Score == results[j].Score {
			if results[i].PassCount == results[j].PassCount {
				return results[i].ProxyURL < results[j].ProxyURL
			}
			return results[i].PassCount > results[j].PassCount
		}
		return results[i].Score > results[j].Score
	})
}

func proxyScheme(proxyURL string) string {
	if i := strings.Index(proxyURL, "://"); i > 0 {
		return strings.ToLower(strings.TrimSpace(proxyURL[:i]))
	}
	return "unknown"
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
