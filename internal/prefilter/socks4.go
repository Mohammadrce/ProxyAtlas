package prefilter

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"strings"
	"time"
)

func dialSOCKS4(ctx context.Context, proxyAddr, network, targetAddr string, timeout time.Duration) (net.Conn, error) {
	if network != "tcp" {
		return nil, fmt.Errorf("socks4 only supports tcp")
	}
	d := &net.Dialer{Timeout: timeout, KeepAlive: 15 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, err
	}

	host, portStr, err := net.SplitHostPort(targetAddr)
	if err != nil {
		conn.Close()
		return nil, err
	}
	portNum, err := parsePort(portStr)
	if err != nil {
		conn.Close()
		return nil, err
	}

	ip := net.ParseIP(host)
	request := make([]byte, 0, 300)
	request = append(request, 0x04, 0x01)
	request = binary.BigEndian.AppendUint16(request, uint16(portNum))

	if ip4 := ip.To4(); ip4 != nil {
		request = append(request, ip4...)
		request = append(request, 0x00)
	} else {
		request = append(request, 0x00, 0x00, 0x00, 0x01)
		request = append(request, 0x00)
		request = append(request, []byte(strings.TrimSpace(host))...)
		request = append(request, 0x00)
	}

	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		conn.Close()
		return nil, err
	}
	if _, err := conn.Write(request); err != nil {
		conn.Close()
		return nil, err
	}

	resp := make([]byte, 8)
	if _, err := conn.Read(resp); err != nil {
		conn.Close()
		return nil, err
	}
	if resp[1] != 0x5A {
		conn.Close()
		return nil, fmt.Errorf("socks4 connect rejected: 0x%02x", resp[1])
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

func parsePort(port string) (int, error) {
	p := 0
	for _, r := range port {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("invalid port: %s", port)
		}
		p = p*10 + int(r-'0')
	}
	if p < 1 || p > 65535 {
		return 0, fmt.Errorf("port out of range: %d", p)
	}
	return p, nil
}
