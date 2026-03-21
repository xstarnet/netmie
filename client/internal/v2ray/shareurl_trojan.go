package v2ray

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// parseTrojan parses a trojan:// share URL.
// Format: trojan://password@server:port?params#remarks
func parseTrojan(rawURL string) (*ProfileItem, error) {
	// Replace trojan:// with https:// for standard URL parsing
	u, err := url.Parse("https" + rawURL[6:])
	if err != nil {
		return nil, fmt.Errorf("invalid trojan URL: %w", err)
	}

	p := &ProfileItem{
		Protocol: "trojan",
	}

	// Password from userinfo
	p.ID = u.User.Username()
	if p.ID == "" {
		return nil, fmt.Errorf("trojan URL missing password")
	}

	// Server address and port
	p.Address = u.Hostname()
	if p.Address == "" {
		return nil, fmt.Errorf("trojan URL missing server address")
	}

	portStr := u.Port()
	if portStr == "" {
		p.Port = 443 // default for trojan
	} else {
		p.Port, err = strconv.Atoi(portStr)
		if err != nil {
			return nil, fmt.Errorf("invalid port: %s", portStr)
		}
	}

	// Remarks from fragment
	p.Remarks = u.Fragment

	// Parse query params
	params := u.Query()
	parseTransportParams(params, p)

	// Trojan requires TLS by default
	if p.StreamSecurity == "" {
		p.StreamSecurity = "tls"
	}

	// Default SNI
	if p.SNI == "" {
		p.SNI = p.Address
	}

	return p, nil
}

// FormatTrojan formats a ProfileItem as a trojan:// share URL.
func FormatTrojan(p *ProfileItem) string {
	params := url.Values{}

	if p.SNI != "" {
		params.Set("sni", p.SNI)
	}
	if p.Network != "" && p.Network != "tcp" {
		params.Set("type", p.Network)
	}
	if p.Fingerprint != "" {
		params.Set("fp", p.Fingerprint)
	}
	if p.ALPN != "" {
		params.Set("alpn", p.ALPN)
	}
	if p.Host != "" {
		params.Set("host", p.Host)
	}
	if p.Path != "" {
		params.Set("path", p.Path)
	}

	host := p.Address
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}

	query := params.Encode()
	if query != "" {
		query = "?" + query
	}

	return fmt.Sprintf("trojan://%s@%s:%d%s#%s",
		url.PathEscape(p.ID), host, p.Port, query, url.PathEscape(p.Remarks))
}
