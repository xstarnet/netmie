package v2ray

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// parseVLESS parses a vless:// share URL.
// Format: vless://uuid@server:port?params#remarks
func parseVLESS(rawURL string) (*ProfileItem, error) {
	// Replace vless:// with https:// for standard URL parsing
	u, err := url.Parse("https" + rawURL[5:])
	if err != nil {
		return nil, fmt.Errorf("invalid vless URL: %w", err)
	}

	p := &ProfileItem{
		Protocol: "vless",
	}

	// UUID from userinfo
	p.ID = u.User.Username()
	if p.ID == "" {
		return nil, fmt.Errorf("vless URL missing UUID")
	}

	// Server address and port
	p.Address = u.Hostname()
	if p.Address == "" {
		return nil, fmt.Errorf("vless URL missing server address")
	}

	portStr := u.Port()
	if portStr == "" {
		return nil, fmt.Errorf("vless URL missing port")
	}
	p.Port, err = strconv.Atoi(portStr)
	if err != nil {
		return nil, fmt.Errorf("invalid port: %s", portStr)
	}

	// Remarks from fragment
	p.Remarks = u.Fragment

	// Parse query params for transport/security
	params := u.Query()
	parseTransportParams(params, p)

	// VLESS encryption defaults to "none"
	if p.Encryption == "" {
		p.Encryption = "none"
	}

	// Validate security
	switch p.StreamSecurity {
	case "tls", "reality", "":
		// ok
	default:
		return nil, fmt.Errorf("unsupported security type: %s", p.StreamSecurity)
	}

	// Reality requires publicKey
	if p.StreamSecurity == "reality" && p.PublicKey == "" {
		return nil, fmt.Errorf("reality security requires pbk (public key)")
	}

	// Default SNI to address if using tls/reality
	if p.SNI == "" && (p.StreamSecurity == "tls" || p.StreamSecurity == "reality") {
		p.SNI = p.Address
	}

	return p, nil
}

// FormatVLESS formats a ProfileItem as a vless:// share URL.
func FormatVLESS(p *ProfileItem) string {
	params := url.Values{}
	params.Set("encryption", "none")

	if p.Network != "" && p.Network != "tcp" {
		params.Set("type", p.Network)
	} else {
		params.Set("type", "tcp")
	}

	if p.StreamSecurity != "" {
		params.Set("security", p.StreamSecurity)
	}

	if p.Flow != "" {
		params.Set("flow", p.Flow)
	}
	if p.SNI != "" {
		params.Set("sni", p.SNI)
	}
	if p.Fingerprint != "" {
		params.Set("fp", p.Fingerprint)
	}
	if p.ALPN != "" {
		params.Set("alpn", p.ALPN)
	}
	if p.PublicKey != "" {
		params.Set("pbk", p.PublicKey)
	}
	if p.ShortID != "" {
		params.Set("sid", p.ShortID)
	}
	if p.SpiderX != "" {
		params.Set("spx", p.SpiderX)
	}
	if p.Path != "" {
		params.Set("path", p.Path)
	}
	if p.Host != "" {
		params.Set("host", p.Host)
	}
	if p.ServiceName != "" {
		params.Set("serviceName", p.ServiceName)
	}
	if p.HeaderType != "" && p.HeaderType != "none" {
		params.Set("headerType", p.HeaderType)
	}

	host := p.Address
	if strings.Contains(host, ":") {
		host = "[" + host + "]" // IPv6
	}

	return fmt.Sprintf("vless://%s@%s:%d?%s#%s",
		p.ID, host, p.Port, params.Encode(), url.PathEscape(p.Remarks))
}
