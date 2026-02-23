package normalize

import "testing"

func TestNormalizeProxy(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"http://1.2.3.4:8080", "http://1.2.3.4:8080", true},
		{"socks5://8.8.8.8:1080", "socks5://8.8.8.8:1080", true},
		{"https://example.com:443", "https://example.com:443", true},
		{"http://badport", "", false},
		{"ftp://1.1.1.1:21", "", false},
	}
	for _, c := range cases {
		got, ok := NormalizeProxy(c.in)
		if ok != c.ok {
			t.Fatalf("NormalizeProxy(%q) ok=%v want %v", c.in, ok, c.ok)
		}
		if ok && got.ProxyURL != c.want {
			t.Fatalf("NormalizeProxy(%q) = %q want %q", c.in, got.ProxyURL, c.want)
		}
	}
}

func TestParseProxyLine(t *testing.T) {
	if got := ParseProxyLine("1.2.3.4:80", "http"); got != "http://1.2.3.4:80" {
		t.Fatalf("unexpected parse result: %q", got)
	}
	if got := ParseProxyLine("# comment", "http"); got != "" {
		t.Fatalf("expected empty for comment line, got %q", got)
	}
}
