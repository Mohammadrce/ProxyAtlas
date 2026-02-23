package normalize

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

var AllowedProtocols = map[string]struct{}{
	"http":   {},
	"https":  {},
	"socks4": {},
	"socks5": {},
}

func ParseProtocols(raw string) ([]string, error) {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(raw)), ",")
	seen := map[string]struct{}{}
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if _, ok := AllowedProtocols[p]; !ok {
			return nil, fmt.Errorf("unsupported protocol: %s", p)
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no protocol selected")
	}
	return out, nil
}

func ParseProxyLine(line, defaultScheme string) string {
	line = strings.TrimSpace(line)
	if line == "" {
		return ""
	}
	if i := strings.Index(line, "#"); i >= 0 {
		line = strings.TrimSpace(line[:i])
	}
	if line == "" {
		return ""
	}
	if !strings.Contains(line, "://") {
		line = defaultScheme + "://" + line
	}
	return line
}

type ParsedProxy struct {
	ProxyURL string
	Scheme   string
	Host     string
	Port     int
}

func NormalizeProxy(raw string) (ParsedProxy, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ParsedProxy{}, false
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if _, ok := AllowedProtocols[scheme]; !ok {
		return ParsedProxy{}, false
	}

	host := strings.TrimSpace(u.Hostname())
	if host == "" {
		return ParsedProxy{}, false
	}
	if strings.ContainsAny(host, " \t\r\n") {
		return ParsedProxy{}, false
	}

	portStr := u.Port()
	if portStr == "" {
		return ParsedProxy{}, false
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return ParsedProxy{}, false
	}

	if ip := net.ParseIP(host); ip == nil {
		host = strings.ToLower(host)
	}

	userinfo := ""
	if u.User != nil {
		username := u.User.Username()
		password, hasPassword := u.User.Password()
		if username != "" {
			if hasPassword {
				userinfo = url.QueryEscape(username) + ":" + url.QueryEscape(password) + "@"
			} else {
				userinfo = url.QueryEscape(username) + "@"
			}
		}
	}

	normalized := fmt.Sprintf("%s://%s%s:%d", scheme, userinfo, host, port)
	return ParsedProxy{
		ProxyURL: normalized,
		Scheme:   scheme,
		Host:     host,
		Port:     port,
	}, true
}
