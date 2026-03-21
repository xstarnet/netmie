package v2ray

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// parseShadowsocks parses a ss:// share URL (SIP002 format).
// Format: ss://base64(method:password)@server:port#remarks
// Or:     ss://base64(method:password@server:port)#remarks (legacy)
func parseShadowsocks(rawURL string) (*ProfileItem, error) {
	// Strip scheme
	rest := strings.TrimPrefix(rawURL, "ss://")

	p := &ProfileItem{
		Protocol: "shadowsocks",
		Network:  "tcp",
	}

	// Extract fragment (remarks)
	if idx := strings.LastIndex(rest, "#"); idx >= 0 {
		p.Remarks, _ = url.PathUnescape(rest[idx+1:])
		rest = rest[:idx]
	}

	// Strip query params (plugin info, etc.)
	queryStr := ""
	if idx := strings.Index(rest, "?"); idx >= 0 {
		queryStr = rest[idx+1:]
		rest = rest[:idx]
	}

	// Try SIP002 format: base64(method:password)@server:port
	if atIdx := strings.LastIndex(rest, "@"); atIdx >= 0 {
		userinfo := rest[:atIdx]
		hostport := rest[atIdx+1:]

		// Decode userinfo
		decoded, err := decodeBase64Flexible(userinfo)
		if err != nil {
			// Maybe it's percent-encoded (AEAD-2022)
			unescaped, unescErr := url.PathUnescape(userinfo)
			if unescErr != nil {
				return nil, fmt.Errorf("failed to decode ss userinfo: %w", err)
			}
			decoded = unescaped
		}

		// Split method:password
		colonIdx := strings.Index(decoded, ":")
		if colonIdx < 0 {
			return nil, fmt.Errorf("ss userinfo missing method:password separator")
		}
		p.SSMethod = decoded[:colonIdx]
		p.SSPassword = decoded[colonIdx+1:]

		// Parse host:port
		var err2 error
		p.Address, p.Port, err2 = parseHostPort(hostport)
		if err2 != nil {
			return nil, fmt.Errorf("invalid ss host:port: %w", err2)
		}
	} else {
		// Legacy format: base64(method:password@server:port)
		decoded, err := decodeBase64Flexible(rest)
		if err != nil {
			return nil, fmt.Errorf("failed to decode ss URL: %w", err)
		}

		atIdx := strings.LastIndex(decoded, "@")
		if atIdx < 0 {
			return nil, fmt.Errorf("invalid ss legacy format: missing @")
		}

		userinfo := decoded[:atIdx]
		hostport := decoded[atIdx+1:]

		colonIdx := strings.Index(userinfo, ":")
		if colonIdx < 0 {
			return nil, fmt.Errorf("ss userinfo missing method:password separator")
		}
		p.SSMethod = userinfo[:colonIdx]
		p.SSPassword = userinfo[colonIdx+1:]

		var err2 error
		p.Address, p.Port, err2 = parseHostPort(hostport)
		if err2 != nil {
			return nil, fmt.Errorf("invalid ss host:port: %w", err2)
		}
	}

	if p.Address == "" {
		return nil, fmt.Errorf("ss URL missing server address")
	}
	if p.Port == 0 {
		return nil, fmt.Errorf("ss URL missing port")
	}

	// Parse transport params from query string if present
	if queryStr != "" {
		params, _ := url.ParseQuery(queryStr)
		if v := params.Get("type"); v != "" {
			p.Network = v
		}
	}

	return p, nil
}

// FormatShadowsocks formats a ProfileItem as a ss:// share URL (SIP002).
func FormatShadowsocks(p *ProfileItem) string {
	userinfo := base64.URLEncoding.EncodeToString(
		[]byte(p.SSMethod + ":" + p.SSPassword))
	// Remove padding
	userinfo = strings.TrimRight(userinfo, "=")

	host := p.Address
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}

	remarks := ""
	if p.Remarks != "" {
		remarks = "#" + url.PathEscape(p.Remarks)
	}

	return fmt.Sprintf("ss://%s@%s:%d%s", userinfo, host, p.Port, remarks)
}

func decodeBase64Flexible(s string) (string, error) {
	// Remove whitespace
	s = strings.TrimSpace(s)

	// Try URL-safe without padding first
	if decoded, err := base64.RawURLEncoding.DecodeString(s); err == nil {
		return string(decoded), nil
	}

	// Add padding and try standard
	if m := len(s) % 4; m != 0 {
		s += strings.Repeat("=", 4-m)
	}

	if decoded, err := base64.StdEncoding.DecodeString(s); err == nil {
		return string(decoded), nil
	}

	if decoded, err := base64.URLEncoding.DecodeString(s); err == nil {
		return string(decoded), nil
	}

	return "", fmt.Errorf("failed to decode base64: %s", strconv.Quote(s))
}
