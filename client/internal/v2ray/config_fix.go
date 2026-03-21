package v2ray

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"strconv"
	"strings"
)

// FixConfigJSON fixes common type issues in xray-core JSON config.
// Specifically: port fields that are strings (e.g., "443") instead of numbers (443).
// This is needed because some servers return port as string, but xray-core requires uint16.
func FixConfigJSON(configJSON []byte) ([]byte, error) {
	var config map[string]interface{}
	if err := json.Unmarshal(configJSON, &config); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}

	// Fix outbounds
	if outbounds, ok := config["outbounds"].([]interface{}); ok {
		for _, outbound := range outbounds {
			if ob, ok := outbound.(map[string]interface{}); ok {
				fixOutboundPorts(ob)
			}
		}
	}

	// Fix inbounds
	if inbounds, ok := config["inbounds"].([]interface{}); ok {
		for _, inbound := range inbounds {
			if ib, ok := inbound.(map[string]interface{}); ok {
				fixPortField(ib, "port")
			}
		}
	}

	// Fix duplicate outbound tags (xray-core rejects duplicates)
	fixDuplicateOutboundTags(config)

	// Ensure inbounds exist (server may only provide outbounds)
	ensureInbounds(config)

	// Ensure direct and block outbounds exist (needed for routing rules)
	ensureUtilityOutbounds(config)

	return json.Marshal(config)
}

// fixOutboundPorts fixes port fields in outbound settings.
// Handles vnext (vmess/vless) and servers (trojan/shadowsocks) formats.
func fixOutboundPorts(ob map[string]interface{}) {
	settings, ok := ob["settings"].(map[string]interface{})
	if !ok {
		return
	}

	// Fix vnext[].port and vnext[].users (vmess/vless)
	if vnext, ok := settings["vnext"].([]interface{}); ok {
		for _, v := range vnext {
			if server, ok := v.(map[string]interface{}); ok {
				fixPortField(server, "port")
			}
		}
	}

	// Fix servers[].port (trojan/shadowsocks)
	if servers, ok := settings["servers"].([]interface{}); ok {
		for _, s := range servers {
			if server, ok := s.(map[string]interface{}); ok {
				fixPortField(server, "port")
			}
		}
	}
}

// StripGeoRoutingRules removes routing rules that depend on geoip/geosite data files.
// This allows xray-core to start without geo data (all traffic goes to proxy).
func StripGeoRoutingRules(configJSON []byte) ([]byte, error) {
	var config map[string]interface{}
	if err := json.Unmarshal(configJSON, &config); err != nil {
		return configJSON, err
	}

	routing, ok := config["routing"].(map[string]interface{})
	if !ok {
		return configJSON, nil // no routing section
	}

	rules, ok := routing["rules"].([]interface{})
	if !ok {
		return configJSON, nil
	}

	// Keep only rules that don't reference geoip: or geosite:
	var filtered []interface{}
	for _, r := range rules {
		rule, ok := r.(map[string]interface{})
		if !ok {
			filtered = append(filtered, r)
			continue
		}
		if hasGeoReference(rule) {
			continue // skip geo-dependent rule
		}
		filtered = append(filtered, r)
	}

	routing["rules"] = filtered
	return json.Marshal(config)
}

// hasGeoReference checks if a routing rule references geoip: or geosite:.
func hasGeoReference(rule map[string]interface{}) bool {
	for _, key := range []string{"domain", "ip"} {
		if vals, ok := rule[key].([]interface{}); ok {
			for _, v := range vals {
				if s, ok := v.(string); ok {
					if strings.HasPrefix(s, "geoip:") || strings.HasPrefix(s, "geosite:") {
						return true
					}
				}
			}
		}
	}
	return false
}

// fixDuplicateOutboundTags deduplicates outbounds with the same tag.
// xray-core requires unique tags (unlike v2fly which allows duplicates for load balancing).
// We randomly pick one among duplicates so each connection uses a different node.
func fixDuplicateOutboundTags(config map[string]interface{}) {
	outbounds, ok := config["outbounds"].([]interface{})
	if !ok {
		return
	}

	// Group by tag
	tagGroups := map[string][]interface{}{}
	var tagOrder []string
	var untagged []interface{}

	for _, ob := range outbounds {
		m, ok := ob.(map[string]interface{})
		if !ok {
			untagged = append(untagged, ob)
			continue
		}
		tag, _ := m["tag"].(string)
		if tag == "" {
			untagged = append(untagged, ob)
			continue
		}
		if _, exists := tagGroups[tag]; !exists {
			tagOrder = append(tagOrder, tag)
		}
		tagGroups[tag] = append(tagGroups[tag], ob)
	}

	// Build result: for each tag, randomly pick one if there are duplicates
	var result []interface{}
	for _, tag := range tagOrder {
		group := tagGroups[tag]
		if len(group) == 1 {
			result = append(result, group[0])
		} else if len(group) > 1 {
			// Random pick
			idx := rand.Intn(len(group))
			result = append(result, group[idx])
		}
	}
	result = append(result, untagged...)

	config["outbounds"] = result
}

// ensureInbounds adds a default HTTP proxy inbound if none exist.
func ensureInbounds(config map[string]interface{}) {
	if inbounds, ok := config["inbounds"].([]interface{}); ok && len(inbounds) > 0 {
		return // already has inbounds
	}

	config["inbounds"] = []map[string]interface{}{
		{
			"tag":      "http-in",
			"listen":   "127.0.0.1",
			"port":     10808,
			"protocol": "http",
		},
	}
}

// ensureUtilityOutbounds adds "direct" and "block" outbounds if they don't exist.
func ensureUtilityOutbounds(config map[string]interface{}) {
	outbounds, _ := config["outbounds"].([]interface{})

	hasDirect := false
	hasBlock := false
	for _, ob := range outbounds {
		m, ok := ob.(map[string]interface{})
		if !ok {
			continue
		}
		tag, _ := m["tag"].(string)
		if tag == "direct" {
			hasDirect = true
		}
		if tag == "block" {
			hasBlock = true
		}
	}

	if !hasDirect {
		outbounds = append(outbounds, map[string]interface{}{
			"tag":      "direct",
			"protocol": "freedom",
		})
	}
	if !hasBlock {
		outbounds = append(outbounds, map[string]interface{}{
			"tag":      "block",
			"protocol": "blackhole",
		})
	}

	config["outbounds"] = outbounds
}

// fixPortField converts a string port value to a number in a map.
func fixPortField(m map[string]interface{}, key string) {
	val, exists := m[key]
	if !exists {
		return
	}

	switch v := val.(type) {
	case string:
		if port, err := strconv.Atoi(v); err == nil && port >= 1 && port <= 65535 {
			m[key] = port
		}
	case float64:
		if int(v) >= 1 && int(v) <= 65535 {
			m[key] = int(v)
		}
	}
}
