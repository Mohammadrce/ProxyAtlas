package prefilter

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	xproxy "golang.org/x/net/proxy"

	"github.com/Mohammadrce/ProxyAtlas/internal/model"
)

type Result struct {
	OK          bool
	LatencyMS   float64
	PassCount   int
	ChecksTotal int
	Reason      string
}

func Check(ctx context.Context, proxyURL string, targets []model.Target, timeout time.Duration, minPass int) Result {
	if timeout <= 0 {
		timeout = 1800 * time.Millisecond
	}
	if minPass < 1 {
		minPass = 1
	}
	if len(targets) == 0 {
		return Result{Reason: "target_errors"}
	}

	client, err := newClient(proxyURL, timeout)
	if err != nil {
		return Result{ChecksTotal: len(targets), Reason: "target_errors"}
	}
	defer closeClient(client)

	passCount := 0
	errorCount := 0
	latencies := make([]float64, 0, len(targets))

	for idx, target := range targets {
		if passCount+len(targets)-idx < minPass {
			break
		}

		start := time.Now()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.URL, nil)
		if err != nil {
			errorCount++
			continue
		}
		req.Header.Set("User-Agent", "ProxyAtlas/1.0")

		resp, err := client.Do(req)
		if err != nil {
			errorCount++
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()

		if resp.StatusCode >= 400 || len(strings.TrimSpace(string(body))) == 0 {
			continue
		}
		passCount++
		latencies = append(latencies, float64(time.Since(start).Milliseconds()))
	}

	if passCount >= minPass {
		return Result{
			OK:          true,
			LatencyMS:   round2(mean(latencies)),
			PassCount:   passCount,
			ChecksTotal: len(targets),
		}
	}

	reason := "insufficient_pass"
	if errorCount >= len(targets) {
		reason = "target_errors"
	}
	return Result{
		OK:          false,
		LatencyMS:   round2(mean(latencies)),
		PassCount:   passCount,
		ChecksTotal: len(targets),
		Reason:      reason,
	}
}

func newClient(proxyURL string, timeout time.Duration) (*http.Client, error) {
	u, err := url.Parse(proxyURL)
	if err != nil {
		return nil, err
	}
	scheme := strings.ToLower(u.Scheme)

	dialer := &net.Dialer{Timeout: timeout, KeepAlive: 15 * time.Second}
	tr := &http.Transport{
		TLSHandshakeTimeout: timeout,
		DialContext:         dialer.DialContext,
		TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
		DisableKeepAlives:   false,
		MaxIdleConns:        2,
		MaxIdleConnsPerHost: 1,
		IdleConnTimeout:     10 * time.Second,
	}

	switch scheme {
	case "http", "https":
		tr.Proxy = http.ProxyURL(u)
	case "socks5":
		sd, err := xproxy.SOCKS5("tcp", u.Host, nil, dialer)
		if err != nil {
			return nil, err
		}
		tr.Proxy = nil
		tr.DialContext = socksDialContext(sd)
	case "socks4":
		tr.Proxy = nil
		tr.DialContext = socks4DialContext(u.Host, timeout)
	default:
		return nil, errors.New("unsupported proxy scheme")
	}

	return &http.Client{Transport: tr, Timeout: timeout}, nil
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
		type res struct {
			c   net.Conn
			err error
		}
		ch := make(chan res, 1)
		go func() {
			c, err := sd.Dial(network, addr)
			ch <- res{c: c, err: err}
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

func mean(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	cp := append([]float64{}, values...)
	sort.Float64s(cp)
	total := 0.0
	for _, v := range cp {
		total += v
	}
	return total / float64(len(cp))
}

func round2(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*100) / 100
}
