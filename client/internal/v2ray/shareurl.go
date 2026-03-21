package v2ray

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// ProfileItem is the intermediate representation of a parsed share URL.
// It captures all protocol/transport/security fields in a flat structure,
// which is then converted to xray-core JSON config.
type ProfileItem struct {
	// Core
	Protocol string // vless, vmess, trojan, shadowsocks
	Address  string
	Port     int
	Remarks  string // display name (from URL fragment)

	// Auth
	ID         string // UUID for vless/vmess, password for trojan
	AlterID    int    // vmess only
	Security   string // vmess encryption method (auto/aes-128-gcm/chacha20-poly1305/none)
	Encryption string // vless encryption (always "none")
	Flow       string // xtls-rprx-vision etc.

	// Shadowsocks specific
	SSMethod   string // encryption method (aes-256-gcm, chacha20-ietf-poly1305, etc.)
	SSPassword string

	// Transport
	Network    string // tcp, ws, grpc, kcp, httpupgrade, splithttp, quic
	HeaderType string // tcp/kcp header type (none, http, srtp, utp, wechat-video)

	// WebSocket / HTTP
	Path        string
	Host        string // request host header
	ServiceName string // grpc serviceName

	// Security (TLS / Reality)
	StreamSecurity string // tls, reality, or empty
	SNI            string
	Fingerprint    string // uTLS fingerprint (chrome, firefox, safari, etc.)
	ALPN           string // comma-separated
	AllowInsecure  bool

	// Reality specific
	PublicKey string
	ShortID   string
	SpiderX   string
}

// ParseShareURL parses a v2ray share URL into a ProfileItem.
// Supported schemes: vless://, vmess://, trojan://, ss://
func ParseShareURL(shareURL string) (*ProfileItem, error) {
	shareURL = strings.TrimSpace(shareURL)
	if shareURL == "" {
		return nil, fmt.Errorf("empty share URL")
	}

	// Determine scheme
	idx := strings.Index(shareURL, "://")
	if idx < 0 {
		return nil, fmt.Errorf("invalid share URL: no scheme found")
	}
	scheme := strings.ToLower(shareURL[:idx])

	switch scheme {
	case "vless":
		return parseVLESS(shareURL)
	case "vmess":
		return parseVMess(shareURL)
	case "trojan":
		return parseTrojan(shareURL)
	case "ss":
		return parseShadowsocks(shareURL)
	default:
		return nil, fmt.Errorf("unsupported scheme: %s", scheme)
	}
}

// ParseMultipleShareURLs parses newline-separated share URLs.
func ParseMultipleShareURLs(content string) ([]*ProfileItem, error) {
	lines := strings.Split(strings.TrimSpace(content), "\n")
	var items []*ProfileItem
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		item, err := ParseShareURL(line)
		if err != nil {
			// Skip unparseable lines but log
			continue
		}
		items = append(items, item)
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("no valid share URLs found")
	}
	return items, nil
}

// Helper: parse standard URI query params commonly used across protocols
func parseTransportParams(params url.Values, p *ProfileItem) {
	// Transport type
	if v := params.Get("type"); v != "" {
		p.Network = v
	}
	// Normalize "raw" → "tcp"
	if p.Network == "raw" {
		p.Network = "tcp"
	}
	if p.Network == "" {
		p.Network = "tcp"
	}

	// Security
	if v := params.Get("security"); v != "" {
		p.StreamSecurity = v
	}

	// TLS params
	p.SNI = params.Get("sni")
	p.Fingerprint = params.Get("fp")
	p.ALPN = params.Get("alpn")
	if params.Get("allowInsecure") == "1" {
		p.AllowInsecure = true
	}

	// Reality params
	p.PublicKey = params.Get("pbk")
	p.ShortID = params.Get("sid")
	p.SpiderX = params.Get("spx")

	// Flow
	if v := params.Get("flow"); v != "" {
		p.Flow = v
	}

	// Transport-specific params
	p.HeaderType = params.Get("headerType")
	p.Path = params.Get("path")
	p.Host = params.Get("host")
	p.ServiceName = params.Get("serviceName")

	// Encryption (vless)
	if v := params.Get("encryption"); v != "" {
		p.Encryption = v
	}
}

// Helper: parse host that may contain IPv6 brackets
func parseHostPort(hostport string) (host string, port int, err error) {
	// Handle IPv6 [::1]:port
	if strings.HasPrefix(hostport, "[") {
		closeBracket := strings.LastIndex(hostport, "]")
		if closeBracket < 0 {
			return "", 0, fmt.Errorf("invalid IPv6 address: %s", hostport)
		}
		host = hostport[1:closeBracket]
		rest := hostport[closeBracket+1:]
		if strings.HasPrefix(rest, ":") {
			port, err = strconv.Atoi(rest[1:])
			if err != nil {
				return "", 0, fmt.Errorf("invalid port: %s", rest[1:])
			}
			if port < 1 || port > 65535 {
				return "", 0, fmt.Errorf("port %d out of range (1-65535)", port)
			}
		}
		return host, port, nil
	}

	// Regular host:port
	lastColon := strings.LastIndex(hostport, ":")
	if lastColon < 0 {
		return hostport, 0, nil
	}
	host = hostport[:lastColon]
	port, err = strconv.Atoi(hostport[lastColon+1:])
	if err != nil {
		return "", 0, fmt.Errorf("invalid port: %s", hostport[lastColon+1:])
	}
	if port < 1 || port > 65535 {
		return "", 0, fmt.Errorf("port %d out of range (1-65535)", port)
	}
	return host, port, nil
}
