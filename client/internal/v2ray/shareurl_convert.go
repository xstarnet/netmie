package v2ray

import (
	"encoding/json"
	"fmt"
	"strings"
)

// DefaultInboundHost is the default listen address for local proxy.
const DefaultInboundHost = "127.0.0.1"

// DefaultInboundPort is the default HTTP proxy port.
const DefaultInboundPort = 10808

// ConvertToXrayJSON converts a ProfileItem to a complete xray-core JSON config.
// The result includes one inbound (HTTP proxy) and one outbound (the proxy server).
func ConvertToXrayJSON(p *ProfileItem, listenHost string, listenPort int) ([]byte, error) {
	if listenHost == "" {
		listenHost = DefaultInboundHost
	}
	if listenPort == 0 {
		listenPort = DefaultInboundPort
	}

	outbound, err := buildOutbound(p)
	if err != nil {
		return nil, fmt.Errorf("failed to build outbound: %w", err)
	}

	config := map[string]interface{}{
		"log": map[string]interface{}{
			"loglevel": "warning",
		},
		"inbounds": []map[string]interface{}{
			{
				"tag":      "http-in",
				"listen":   listenHost,
				"port":     listenPort,
				"protocol": "http",
			},
		},
		"outbounds": []interface{}{
			outbound,
			map[string]interface{}{
				"tag":      "direct",
				"protocol": "freedom",
			},
			map[string]interface{}{
				"tag":      "block",
				"protocol": "blackhole",
			},
		},
		"routing": buildDefaultRouting(),
	}

	return json.MarshalIndent(config, "", "  ")
}

// ConvertToXrayOutboundJSON converts a ProfileItem to just the outbound JSON object.
// Useful when merging with existing config that already has inbounds.
func ConvertToXrayOutboundJSON(p *ProfileItem) ([]byte, error) {
	outbound, err := buildOutbound(p)
	if err != nil {
		return nil, err
	}
	return json.MarshalIndent(outbound, "", "  ")
}

func buildOutbound(p *ProfileItem) (map[string]interface{}, error) {
	outbound := map[string]interface{}{
		"tag": "proxy",
	}

	// Protocol and settings
	switch p.Protocol {
	case "vless":
		outbound["protocol"] = "vless"
		outbound["settings"] = buildVLESSSettings(p)
	case "vmess":
		outbound["protocol"] = "vmess"
		outbound["settings"] = buildVMessSettings(p)
	case "trojan":
		outbound["protocol"] = "trojan"
		outbound["settings"] = buildTrojanSettings(p)
	case "shadowsocks":
		outbound["protocol"] = "shadowsocks"
		outbound["settings"] = buildShadowsocksSettings(p)
	default:
		return nil, fmt.Errorf("unsupported protocol: %s", p.Protocol)
	}

	// Stream settings
	stream := buildStreamSettings(p)
	if stream != nil {
		outbound["streamSettings"] = stream
	}

	return outbound, nil
}

func buildVLESSSettings(p *ProfileItem) map[string]interface{} {
	user := map[string]interface{}{
		"id":         p.ID,
		"encryption": "none",
	}
	if p.Flow != "" {
		user["flow"] = p.Flow
	}

	return map[string]interface{}{
		"vnext": []map[string]interface{}{
			{
				"address": p.Address,
				"port":    p.Port,
				"users":   []map[string]interface{}{user},
			},
		},
	}
}

func buildVMessSettings(p *ProfileItem) map[string]interface{} {
	security := p.Security
	if security == "" {
		security = "auto"
	}

	return map[string]interface{}{
		"vnext": []map[string]interface{}{
			{
				"address": p.Address,
				"port":    p.Port,
				"users": []map[string]interface{}{
					{
						"id":       p.ID,
						"alterId":  p.AlterID,
						"security": security,
					},
				},
			},
		},
	}
}

func buildTrojanSettings(p *ProfileItem) map[string]interface{} {
	return map[string]interface{}{
		"servers": []map[string]interface{}{
			{
				"address":  p.Address,
				"port":     p.Port,
				"password": p.ID,
			},
		},
	}
}

func buildShadowsocksSettings(p *ProfileItem) map[string]interface{} {
	return map[string]interface{}{
		"servers": []map[string]interface{}{
			{
				"address":  p.Address,
				"port":     p.Port,
				"method":   p.SSMethod,
				"password": p.SSPassword,
			},
		},
	}
}

func buildStreamSettings(p *ProfileItem) map[string]interface{} {
	stream := map[string]interface{}{
		"network": p.Network,
	}

	// Security
	switch p.StreamSecurity {
	case "tls":
		stream["security"] = "tls"
		stream["tlsSettings"] = buildTLSSettings(p)
	case "reality":
		stream["security"] = "reality"
		stream["realitySettings"] = buildRealitySettings(p)
	}

	// Transport-specific settings
	switch p.Network {
	case "tcp":
		if p.HeaderType != "" && p.HeaderType != "none" {
			stream["tcpSettings"] = buildTCPSettings(p)
		}
	case "ws":
		stream["wsSettings"] = buildWSSettings(p)
	case "grpc":
		stream["grpcSettings"] = buildGRPCSettings(p)
	case "kcp":
		stream["kcpSettings"] = buildKCPSettings(p)
	case "httpupgrade":
		stream["httpupgradeSettings"] = buildHTTPUpgradeSettings(p)
	case "splithttp":
		stream["splithttpSettings"] = buildSplitHTTPSettings(p)
	case "quic":
		stream["quicSettings"] = buildQUICSettings(p)
	}

	return stream
}

func buildTLSSettings(p *ProfileItem) map[string]interface{} {
	tls := map[string]interface{}{}

	if p.SNI != "" {
		tls["serverName"] = p.SNI
	}
	if p.Fingerprint != "" {
		tls["fingerprint"] = p.Fingerprint
	}
	if p.ALPN != "" {
		tls["alpn"] = strings.Split(p.ALPN, ",")
	}
	if p.AllowInsecure {
		tls["allowInsecure"] = true
	}

	return tls
}

func buildRealitySettings(p *ProfileItem) map[string]interface{} {
	reality := map[string]interface{}{
		"show": false,
	}

	if p.SNI != "" {
		reality["serverName"] = p.SNI
	}
	if p.Fingerprint != "" {
		reality["fingerprint"] = p.Fingerprint
	} else {
		reality["fingerprint"] = "chrome" // default for reality
	}
	if p.PublicKey != "" {
		reality["publicKey"] = p.PublicKey
	}
	if p.ShortID != "" {
		reality["shortId"] = p.ShortID
	}
	if p.SpiderX != "" {
		reality["spiderX"] = p.SpiderX
	}

	return reality
}

func buildTCPSettings(p *ProfileItem) map[string]interface{} {
	tcp := map[string]interface{}{
		"header": map[string]interface{}{
			"type": p.HeaderType,
		},
	}

	// If HTTP header type, add request details
	if p.HeaderType == "http" {
		request := map[string]interface{}{
			"version": "1.1",
			"method":  "GET",
			"path":    []string{"/"},
		}
		if p.Path != "" {
			request["path"] = []string{p.Path}
		}
		headers := map[string]interface{}{
			"Connection":      []string{"keep-alive"},
			"Pragma":          []string{"no-cache"},
			"Accept-Encoding": []string{"gzip, deflate"},
		}
		if p.Host != "" {
			headers["Host"] = strings.Split(p.Host, ",")
		}
		request["headers"] = headers

		if header, ok := tcp["header"].(map[string]interface{}); ok {
			header["request"] = request
		}
	}

	return tcp
}

func buildWSSettings(p *ProfileItem) map[string]interface{} {
	ws := map[string]interface{}{}

	if p.Path != "" {
		ws["path"] = p.Path
	} else {
		ws["path"] = "/"
	}
	if p.Host != "" {
		ws["headers"] = map[string]interface{}{
			"Host": p.Host,
		}
	}

	return ws
}

func buildGRPCSettings(p *ProfileItem) map[string]interface{} {
	grpc := map[string]interface{}{}

	if p.ServiceName != "" {
		grpc["serviceName"] = p.ServiceName
	} else if p.Path != "" {
		grpc["serviceName"] = p.Path
	}
	if p.Host != "" {
		grpc["authority"] = p.Host
	}

	return grpc
}

func buildKCPSettings(p *ProfileItem) map[string]interface{} {
	kcp := map[string]interface{}{
		"mtu":              1350,
		"tti":              50,
		"uplinkCapacity":   12,
		"downlinkCapacity": 100,
		"congestion":       false,
		"readBufferSize":   2,
		"writeBufferSize":  2,
		"header": map[string]interface{}{
			"type": "none",
		},
	}

	if p.HeaderType != "" {
		kcp["header"] = map[string]interface{}{
			"type": p.HeaderType,
		}
	}
	if p.Path != "" {
		kcp["seed"] = p.Path
	}

	return kcp
}

func buildHTTPUpgradeSettings(p *ProfileItem) map[string]interface{} {
	hu := map[string]interface{}{}

	if p.Path != "" {
		hu["path"] = p.Path
	} else {
		hu["path"] = "/"
	}
	if p.Host != "" {
		hu["host"] = p.Host
	}

	return hu
}

func buildSplitHTTPSettings(p *ProfileItem) map[string]interface{} {
	sh := map[string]interface{}{}

	if p.Path != "" {
		sh["path"] = p.Path
	} else {
		sh["path"] = "/"
	}
	if p.Host != "" {
		sh["host"] = p.Host
	}

	return sh
}

func buildQUICSettings(p *ProfileItem) map[string]interface{} {
	quic := map[string]interface{}{
		"security": "none",
		"key":      "",
		"header": map[string]interface{}{
			"type": "none",
		},
	}

	if p.Host != "" {
		quic["security"] = p.Host
	}
	if p.Path != "" {
		quic["key"] = p.Path
	}
	if p.HeaderType != "" {
		quic["header"] = map[string]interface{}{
			"type": p.HeaderType,
		}
	}

	return quic
}

// buildDefaultRouting generates routing rules for China-direct, others-proxy.
// Requires geoip.dat and geosite.dat to be available in the xray asset directory.
func buildDefaultRouting() map[string]interface{} {
	return map[string]interface{}{
		"domainStrategy": "IPIfNonMatch",
		"rules": []map[string]interface{}{
			// Block common ad/tracking domains
			{
				"type":        "field",
				"domain":      []string{"geosite:category-ads-all"},
				"outboundTag": "block",
			},
			// China domains → direct
			{
				"type":        "field",
				"domain":      []string{"geosite:cn"},
				"outboundTag": "direct",
			},
			// China IPs → direct
			{
				"type":        "field",
				"ip":          []string{"geoip:cn"},
				"outboundTag": "direct",
			},
			// Private/LAN IPs → direct
			{
				"type":        "field",
				"ip":          []string{"geoip:private"},
				"outboundTag": "direct",
			},
			// Everything else → proxy (implicit: unmatched traffic goes to first outbound)
		},
	}
}
