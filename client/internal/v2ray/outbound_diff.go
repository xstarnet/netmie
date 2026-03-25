package v2ray

import (
	"encoding/json"
	"sort"
	"strings"
)

// ExtractOutboundAddresses extracts server addresses from outbounds in raw JSON config.
// Returns a sorted, deduplicated list of "address:port" strings.
func ExtractOutboundAddresses(rawJSON []byte) []string {
	var config struct {
		Outbounds []json.RawMessage `json:"outbounds"`
	}
	if err := json.Unmarshal(rawJSON, &config); err != nil {
		return nil
	}

	seen := make(map[string]bool)
	for _, ob := range config.Outbounds {
		var outbound struct {
			Protocol string `json:"protocol"`
			Settings struct {
				// vmess, vless, trojan
				VNext []struct {
					Address string `json:"address"`
					Port    int    `json:"port"`
				} `json:"vnext"`
				// shadowsocks
				Servers []struct {
					Address string `json:"address"`
					Port    int    `json:"port"`
				} `json:"servers"`
			} `json:"settings"`
		}
		if err := json.Unmarshal(ob, &outbound); err != nil {
			continue
		}

		// Skip non-proxy outbounds (freedom, blackhole, etc.)
		switch outbound.Protocol {
		case "freedom", "blackhole", "dns", "loopback":
			continue
		}

		for _, v := range outbound.Settings.VNext {
			if v.Address != "" {
				seen[v.Address] = true
			}
		}
		for _, s := range outbound.Settings.Servers {
			if s.Address != "" {
				seen[s.Address] = true
			}
		}
	}

	var addrs []string
	for addr := range seen {
		addrs = append(addrs, addr)
	}
	sort.Strings(addrs)
	return addrs
}

// OutboundAddressesChanged compares outbound addresses between two raw JSON configs.
// Returns true if the addresses differ.
func OutboundAddressesChanged(oldJSON, newJSON []byte) bool {
	oldAddrs := ExtractOutboundAddresses(oldJSON)
	newAddrs := ExtractOutboundAddresses(newJSON)

	if len(oldAddrs) != len(newAddrs) {
		return true
	}

	return strings.Join(oldAddrs, ",") != strings.Join(newAddrs, ",")
}
