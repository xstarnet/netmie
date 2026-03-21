package v2ray

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// vmessJSON is the JSON structure inside a vmess:// base64 payload.
// This is the de facto standard format used by v2rayN.
type vmessJSON struct {
	V    interface{} `json:"v"`    // version, can be string or int
	PS   string      `json:"ps"`   // remarks
	Add  string      `json:"add"`  // server address
	Port interface{} `json:"port"` // port, can be string or int
	ID   string      `json:"id"`   // UUID
	Aid  interface{} `json:"aid"`  // alterId, can be string or int
	Scy  string      `json:"scy"`  // security/encryption method
	Net  string      `json:"net"`  // network/transport
	Type string      `json:"type"` // header type (for tcp/kcp)
	Host string      `json:"host"` // request host
	Path string      `json:"path"` // path
	TLS  string      `json:"tls"`  // tls
	SNI  string      `json:"sni"`  // SNI
	ALPN string      `json:"alpn"` // ALPN
	FP   string      `json:"fp"`   // fingerprint
}

// parseVMess parses a vmess:// share URL.
// Format: vmess://base64(JSON)
func parseVMess(rawURL string) (*ProfileItem, error) {
	// Strip scheme
	encoded := strings.TrimPrefix(rawURL, "vmess://")
	encoded = strings.TrimSpace(encoded)

	// Add base64 padding if needed
	if m := len(encoded) % 4; m != 0 {
		encoded += strings.Repeat("=", 4-m)
	}

	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		// Try URL-safe base64
		decoded, err = base64.URLEncoding.DecodeString(encoded)
		if err != nil {
			return nil, fmt.Errorf("failed to decode vmess base64: %w", err)
		}
	}

	var vj vmessJSON
	if err := json.Unmarshal(decoded, &vj); err != nil {
		return nil, fmt.Errorf("failed to parse vmess JSON: %w", err)
	}

	p := &ProfileItem{
		Protocol: "vmess",
	}

	// Address
	p.Address = vj.Add
	if p.Address == "" {
		return nil, fmt.Errorf("vmess config missing address")
	}

	// Port (can be string or number)
	p.Port, err = toInt(vj.Port)
	if err != nil {
		return nil, fmt.Errorf("invalid vmess port: %w", err)
	}
	if p.Port < 1 || p.Port > 65535 {
		return nil, fmt.Errorf("vmess port %d out of range (1-65535)", p.Port)
	}

	// UUID
	p.ID = vj.ID
	if p.ID == "" {
		return nil, fmt.Errorf("vmess config missing id")
	}

	// AlterID
	p.AlterID, _ = toInt(vj.Aid)

	// Security (encryption method)
	p.Security = vj.Scy
	if p.Security == "" {
		p.Security = "auto"
	}

	// Remarks
	p.Remarks = vj.PS

	// Network/transport
	p.Network = vj.Net
	if p.Network == "" {
		p.Network = "tcp"
	}

	// Header type
	p.HeaderType = vj.Type

	// Host and path
	p.Host = vj.Host
	p.Path = vj.Path

	// TLS
	if vj.TLS == "tls" {
		p.StreamSecurity = "tls"
	}

	// SNI, ALPN, fingerprint
	p.SNI = vj.SNI
	p.ALPN = vj.ALPN
	p.Fingerprint = vj.FP

	// Default SNI (only when TLS is enabled)
	if p.SNI == "" && p.StreamSecurity != "" {
		if p.Host != "" {
			p.SNI = p.Host
		} else {
			p.SNI = p.Address
		}
	}

	return p, nil
}

// FormatVMess formats a ProfileItem as a vmess:// share URL (v2rayN format).
func FormatVMess(p *ProfileItem) string {
	vj := vmessJSON{
		V:    "2",
		PS:   p.Remarks,
		Add:  p.Address,
		Port: p.Port,
		ID:   p.ID,
		Aid:  p.AlterID,
		Scy:  p.Security,
		Net:  p.Network,
		Type: p.HeaderType,
		Host: p.Host,
		Path: p.Path,
		SNI:  p.SNI,
		ALPN: p.ALPN,
		FP:   p.Fingerprint,
	}
	if p.StreamSecurity == "tls" {
		vj.TLS = "tls"
	}

	data, err := json.Marshal(vj)
	if err != nil {
		return ""
	}
	return "vmess://" + base64.StdEncoding.EncodeToString(data)
}

func toInt(v interface{}) (int, error) {
	switch val := v.(type) {
	case float64:
		return int(val), nil
	case int:
		return val, nil
	case string:
		return strconv.Atoi(val)
	case nil:
		return 0, nil
	default:
		return 0, fmt.Errorf("cannot convert %T to int", v)
	}
}
