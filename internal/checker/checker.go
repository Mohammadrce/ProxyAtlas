package checker

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"math"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	xproxy "golang.org/x/net/proxy"

	"github.com/Mohammadrce/ProxyAtlas/internal/model"
	"github.com/Mohammadrce/ProxyAtlas/internal/scoring"
)

type Options struct {
	Workers          int
	ConnectTimeout   time.Duration
	RequestTimeout   time.Duration
	MinPass          int
	MaxLatency       time.Duration
	StabilityRetries int
	StabilityGap     time.Duration
	Verbose          bool
	Targets          []model.Target
	LocalIP          string
	Mode             string
}

type Task struct {
	ProxyURL    string
	SourceHits  int
	Scheme      string
	SourceScore float64
}

func Evaluate(ctx context.Context, tasks []Task, opts Options) []model.CheckRecord {
	if len(tasks) == 0 {
		return nil
	}
	if opts.Workers < 1 {
		opts.Workers = 1
	}
	if opts.Workers > len(tasks) {
		opts.Workers = len(tasks)
	}

	jobs := make(chan Task, opts.Workers*2)
	out := make(chan model.CheckRecord, opts.Workers*2)

	var wg sync.WaitGroup
	for i := 0; i < opts.Workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for task := range jobs {
				record := evaluateOne(ctx, task, opts)
				select {
				case out <- record:
				case <-ctx.Done():
					return
				}
			}
		}()
	}

	go func() {
		defer close(jobs)
		for _, t := range tasks {
			select {
			case jobs <- t:
			case <-ctx.Done():
				return
			}
		}
	}()

	go func() {
		wg.Wait()
		close(out)
	}()

	results := make([]model.CheckRecord, 0, len(tasks))
	for r := range out {
		results = append(results, r)
	}
	return results
}

func DetectLocalIP(ctx context.Context, target model.Target, timeout time.Duration) string {
	if strings.TrimSpace(target.URL) == "" {
		return ""
	}
	client := &http.Client{Timeout: timeout}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.URL, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", "ProxyAtlas/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 32*1024))
	if resp.StatusCode >= 400 {
		return ""
	}
	return extractIP(target.Kind, body)
}

func evaluateOne(ctx context.Context, task Task, opts Options) model.CheckRecord {
	targets := rotateTargets(opts.Targets, task.ProxyURL)
	mode := strings.ToLower(strings.TrimSpace(opts.Mode))
	if mode == "" {
		mode = "strict"
	}

	client, err := newClient(task.ProxyURL, opts.ConnectTimeout, opts.RequestTimeout)
	if err != nil {
		return model.CheckRecord{
			ProxyURL:       task.ProxyURL,
			CheckedAtUTC:   time.Now().UTC().Format(time.RFC3339),
			Mode:           mode,
			AttemptRounds:  1,
			PassCount:      0,
			ChecksTotal:    len(targets),
			AvgLatencyMS:   0,
			P95LatencyMS:   0,
			SuccessTargets: nil,
			FailedTargets:  targetNames(targets),
			ExitIP:         "",
			LocalIP:        opts.LocalIP,
			Anonymous:      false,
			HeaderLeaks:    nil,
			Stable:         false,
			Score:          0,
			Tier:           "Reject",
			Status:         "rejected",
			StatusReason:   "target_errors",
			RejectionStage: "transport",
			SourceHits:     task.SourceHits,
		}
	}
	defer closeClient(client)

	latencies := make([]float64, 0, len(targets))
	successTargets := make([]string, 0, len(targets))
	failedTargets := make([]string, 0, len(targets))
	headerLeaks := map[string]struct{}{}
	exitIP := ""
	targetErrorCount := 0

	for idx, t := range targets {
		remaining := len(targets) - idx
		if opts.MinPass > 0 && (len(successTargets)+remaining) < opts.MinPass {
			failedTargets = append(failedTargets, t.Name)
			continue
		}

		statusOK, body, elapsedMS, reqErr := doRequest(ctx, client, t.URL)
		if reqErr != nil {
			targetErrorCount++
			failedTargets = append(failedTargets, t.Name)
			continue
		}
		if !statusOK || len(strings.TrimSpace(string(body))) == 0 {
			failedTargets = append(failedTargets, t.Name)
			continue
		}

		successTargets = append(successTargets, t.Name)
		latencies = append(latencies, elapsedMS)
		if ip := extractIP(t.Kind, body); ip != "" && exitIP == "" {
			exitIP = ip
		}
		if t.Kind == "headers" {
			for _, leak := range detectHeaderLeaks(body) {
				headerLeaks[leak] = struct{}{}
			}
		}
	}

	passCount := len(successTargets)
	checksTotal := len(targets)
	avgLatency := mean(latencies)
	p95 := percentile95(latencies)
	maxLatencyMS := float64(opts.MaxLatency.Milliseconds())

	stable := passCount >= opts.MinPass && (opts.MaxLatency <= 0 || avgLatency <= maxLatencyMS)
	attemptRounds := 1
	if stable && opts.StabilityRetries > 0 {
		for i := 0; i < opts.StabilityRetries; i++ {
			attemptRounds++
			if opts.StabilityGap > 0 {
				time.Sleep(opts.StabilityGap)
			}
			rPass, rAvg, rErr := quickStabilityCheck(ctx, client, targets)
			if rErr >= len(targets) || rPass < opts.MinPass || (opts.MaxLatency > 0 && rAvg > maxLatencyMS) {
				stable = false
				break
			}
		}
	}

	leaks := mapKeys(headerLeaks)
	sort.Strings(leaks)
	anonymous := len(leaks) == 0 && exitIP != "" && (opts.LocalIP == "" || exitIP != opts.LocalIP)

	score := scoring.Score(scoring.Input{
		PassCount:    passCount,
		ChecksTotal:  checksTotal,
		Stable:       stable,
		AvgLatencyMS: avgLatency,
		MaxLatencyMS: maxLatencyMS,
		SourceHits:   task.SourceHits,
		SourceWeight: task.SourceScore,
		Anonymous:    anonymous,
	})
	tier := scoring.Tier(score)

	status := "rejected"
	reason := "insufficient_pass"
	rejectionStage := "validation"

	switch {
	case targetErrorCount >= checksTotal:
		reason = "target_errors"
		rejectionStage = "connectivity"
	case passCount < opts.MinPass:
		reason = "insufficient_pass"
		rejectionStage = "validation"
	case opts.MaxLatency > 0 && avgLatency > maxLatencyMS:
		reason = "high_latency"
		rejectionStage = "latency"
	case !stable:
		reason = "unstable"
		rejectionStage = "stability"
	case !anonymous:
		reason = "not_anonymous"
		rejectionStage = "anonymity"
	default:
		status = "healthy"
		reason = ""
		rejectionStage = ""
	}

	return model.CheckRecord{
		ProxyURL:       task.ProxyURL,
		CheckedAtUTC:   time.Now().UTC().Format(time.RFC3339),
		Mode:           mode,
		AttemptRounds:  attemptRounds,
		PassCount:      passCount,
		ChecksTotal:    checksTotal,
		AvgLatencyMS:   round2(avgLatency),
		P95LatencyMS:   round2(p95),
		SuccessTargets: successTargets,
		FailedTargets:  failedTargets,
		ExitIP:         exitIP,
		LocalIP:        opts.LocalIP,
		Anonymous:      anonymous,
		HeaderLeaks:    leaks,
		Stable:         stable,
		Score:          round2(score),
		Tier:           tier,
		Status:         status,
		StatusReason:   reason,
		RejectionStage: rejectionStage,
		SourceHits:     task.SourceHits,
	}
}

func quickStabilityCheck(ctx context.Context, client *http.Client, targets []model.Target) (int, float64, int) {
	if len(targets) == 0 {
		return 0, 0, 0
	}
	idx := rand.Intn(len(targets))
	ordered := append([]model.Target{}, targets[idx:]...)
	ordered = append(ordered, targets[:idx]...)
	if len(ordered) > 3 {
		ordered = ordered[:3]
	}

	latencies := make([]float64, 0, len(ordered))
	passCount := 0
	errCount := 0
	for _, t := range ordered {
		ok, body, ms, err := doRequest(ctx, client, t.URL)
		if err != nil {
			errCount++
			continue
		}
		if !ok || len(strings.TrimSpace(string(body))) == 0 {
			continue
		}
		passCount++
		latencies = append(latencies, ms)
	}
	return passCount, mean(latencies), errCount
}

func doRequest(ctx context.Context, client *http.Client, targetURL string) (bool, []byte, float64, error) {
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return false, nil, 0, err
	}
	req.Header.Set("User-Agent", "ProxyAtlas/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return false, nil, 0, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	elapsed := float64(time.Since(start).Milliseconds())
	return resp.StatusCode < 400, body, elapsed, nil
}

func newClient(proxyURL string, connectTimeout, requestTimeout time.Duration) (*http.Client, error) {
	u, err := url.Parse(proxyURL)
	if err != nil {
		return nil, err
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	baseDialer := &net.Dialer{Timeout: connectTimeout, KeepAlive: 15 * time.Second}
	tr := &http.Transport{
		TLSHandshakeTimeout: connectTimeout,
		DialContext:         baseDialer.DialContext,
		TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
		DisableKeepAlives:   false,
		MaxIdleConns:        4,
		MaxIdleConnsPerHost: 1,
		IdleConnTimeout:     15 * time.Second,
	}
	switch scheme {
	case "http", "https":
		tr.Proxy = http.ProxyURL(u)
	case "socks5":
		sd, err := xproxy.SOCKS5("tcp", u.Host, nil, baseDialer)
		if err != nil {
			return nil, err
		}
		tr.Proxy = nil
		tr.DialContext = socksDialContext(sd)
	case "socks4":
		tr.Proxy = nil
		tr.DialContext = socks4DialContext(u.Host, connectTimeout)
	default:
		return nil, net.UnknownNetworkError("unsupported proxy scheme")
	}
	return &http.Client{Timeout: requestTimeout, Transport: tr}, nil
}

func closeClient(client *http.Client) {
	if client == nil || client.Transport == nil {
		return
	}
	if tr, ok := client.Transport.(*http.Transport); ok {
		tr.CloseIdleConnections()
	}
}

func socksDialContext(sd xproxy.Dialer) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		type result struct {
			c   net.Conn
			err error
		}
		ch := make(chan result, 1)
		go func() {
			c, err := sd.Dial(network, addr)
			ch <- result{c: c, err: err}
		}()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case r := <-ch:
			return r.c, r.err
		}
	}
}

func socks4DialContext(proxyAddr string, timeout time.Duration) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		return dialSOCKS4(ctx, proxyAddr, network, addr, timeout)
	}
}

func rotateTargets(targets []model.Target, key string) []model.Target {
	if len(targets) <= 1 {
		return targets
	}
	h := fnv32a(key)
	offset := int(h % uint32(len(targets)))
	rot := append([]model.Target{}, targets[offset:]...)
	rot = append(rot, targets[:offset]...)
	return rot
}

func extractIP(kind string, body []byte) string {
	text := strings.TrimSpace(string(body))
	if text == "" {
		return ""
	}

	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(strings.ToLower(line), "ip=") {
			candidate := strings.TrimSpace(strings.TrimPrefix(line, "ip="))
			if ip := net.ParseIP(candidate); ip != nil {
				return ip.String()
			}
		}
	}

	if kind == "ip" || kind == "headers" || kind == "text" || kind == "json" {
		if ip := findIP(text); ip != "" {
			return ip
		}
	}
	return ""
}

var ipRegex = regexp.MustCompile(`(?i)\b((?:\d{1,3}\.){3}\d{1,3}|[a-f0-9:]{2,})\b`)

func findIP(s string) string {
	m := ipRegex.FindStringSubmatch(s)
	if len(m) == 0 {
		return ""
	}
	candidate := m[1]
	if ip := net.ParseIP(candidate); ip != nil {
		return ip.String()
	}
	return ""
}

func detectHeaderLeaks(body []byte) []string {
	leaks := make(map[string]struct{})
	needle := []string{"via", "x-forwarded-for", "forwarded", "x-real-ip"}
	text := strings.ToLower(string(body))
	for _, n := range needle {
		if strings.Contains(text, "\""+n+"\"") || strings.Contains(text, n+":") {
			leaks[n] = struct{}{}
		}
	}
	var obj map[string]any
	if err := json.Unmarshal(body, &obj); err == nil {
		if headers, ok := obj["headers"].(map[string]any); ok {
			for key := range headers {
				k := strings.ToLower(strings.TrimSpace(key))
				for _, n := range needle {
					if k == n {
						leaks[n] = struct{}{}
					}
				}
			}
		}
	}
	return mapKeys(leaks)
}

func mean(values []float64) float64 {
	if len(values) == 0 {
		return math.MaxFloat64
	}
	total := 0.0
	for _, v := range values {
		total += v
	}
	return total / float64(len(values))
}

func percentile95(values []float64) float64 {
	if len(values) == 0 {
		return math.MaxFloat64
	}
	cp := append([]float64{}, values...)
	sort.Float64s(cp)
	idx := int(math.Ceil(float64(len(cp))*0.95)) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cp) {
		idx = len(cp) - 1
	}
	return cp[idx]
}

func mapKeys(m map[string]struct{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

func targetNames(targets []model.Target) []string {
	out := make([]string, 0, len(targets))
	for _, t := range targets {
		out = append(out, t.Name)
	}
	return out
}

func round2(v float64) float64 {
	if math.IsInf(v, 0) || math.IsNaN(v) {
		return 0
	}
	if math.Abs(v) > 1e15 {
		return 0
	}
	return math.Round(v*100) / 100
}

func fnv32a(s string) uint32 {
	h := uint32(2166136261)
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return h
}
