package v2ray

import (
	"encoding/json"
	"fmt"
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

// fixDuplicateOutboundTags deduplicates outbounds with the same tag by renaming them.
// xray-core requires unique tags (unlike v2fly which allows duplicates for load balancing).
// Duplicates are renamed to "tag-0", "tag-1", etc. and a balancer + observatory are added
// so that xray-core can load-balance across all renamed outbounds automatically.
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

	// Build result: rename duplicates with index suffix
	var result []interface{}
	var balancerSelectors []string // tags that need balancing
	hasDuplicates := false

	for _, tag := range tagOrder {
		group := tagGroups[tag]
		if len(group) == 1 {
			result = append(result, group[0])
		} else if len(group) > 1 {
			hasDuplicates = true
			// Rename each duplicate: "proxy" → "proxy-0", "proxy-1", ...
			for i, ob := range group {
				if m, ok := ob.(map[string]interface{}); ok {
					newTag := fmt.Sprintf("%s-%d", tag, i)
					m["tag"] = newTag
				}
				result = append(result, ob)
			}
			balancerSelectors = append(balancerSelectors, fmt.Sprintf("%s-", tag))
		}
	}
	result = append(result, untagged...)
	config["outbounds"] = result

	// If there were duplicates, add balancer and observatory for load balancing
	if hasDuplicates && len(balancerSelectors) > 0 {
		addBalancerForDuplicates(config, balancerSelectors)
	}
}

// addBalancerForDuplicates adds balancer routing and observatory for renamed duplicate outbounds.
func addBalancerForDuplicates(config map[string]interface{}, selectors []string) {
	// Build balancers
	var balancers []interface{}
	for _, sel := range selectors {
		balancerTag := sel + "balancer"
		balancers = append(balancers, map[string]interface{}{
			"tag":      balancerTag,
			"selector": []string{sel},
			"strategy": map[string]interface{}{
				"type": "leastPing",
			},
		})
	}

	// Update routing: add balancers and convert matching outboundTag rules to balancerTag
	routing, _ := config["routing"].(map[string]interface{})
	if routing == nil {
		routing = map[string]interface{}{
			"domainStrategy": "IPIfNonMatch",
		}
	}

	// Add balancers to routing
	routing["balancers"] = balancers

	// For each selector prefix (e.g. "proxy-"), find routing rules that pointed to the
	// original tag (e.g. "proxy") and convert them to use the balancerTag instead.
	rules, _ := routing["rules"].([]interface{})
	for _, sel := range selectors {
		originalTag := strings.TrimSuffix(sel, "-")
		balancerTag := sel + "balancer"
		converted := false
		for _, r := range rules {
			rule, ok := r.(map[string]interface{})
			if !ok {
				continue
			}
			if outTag, ok := rule["outboundTag"].(string); ok && outTag == originalTag {
				delete(rule, "outboundTag")
				rule["balancerTag"] = balancerTag
				converted = true
			}
		}
		// If no existing rule was converted, add a catch-all rule for this balancer
		if !converted {
			rules = append(rules, map[string]interface{}{
				"type":        "field",
				"network":     "tcp,udp",
				"balancerTag": balancerTag,
			})
		}
	}
	routing["rules"] = rules

	config["routing"] = routing

	// Add observatory for health checking
	config["observatory"] = map[string]interface{}{
		"subjectSelector": selectors,
		"probeURL":        "https://www.google.com/generate_204",
		"probeInterval":   "1m",
	}

	// Set log level to "info" so observatory/balancer activity is visible
	logCfg, _ := config["log"].(map[string]interface{})
	if logCfg == nil {
		logCfg = map[string]interface{}{}
	}
	logCfg["loglevel"] = "info"
	config["log"] = logCfg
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

// InjectLogPath sets xray-core's error log to the given file path in the config JSON.
func InjectLogPath(configJSON []byte, logPath string) ([]byte, error) {
	var config map[string]interface{}
	if err := json.Unmarshal(configJSON, &config); err != nil {
		return configJSON, err
	}

	logCfg, _ := config["log"].(map[string]interface{})
	if logCfg == nil {
		logCfg = map[string]interface{}{}
	}
	// Use a separate file for xray-core logs to avoid fd conflicts with logrus
	xrayLogPath := strings.TrimSuffix(logPath, ".log") + "-xray.log"
	logCfg["error"] = xrayLogPath
	logCfg["access"] = xrayLogPath
	config["log"] = logCfg

	return json.Marshal(config)
}

// EnsureGeoRoutingRules ensures geo-based routing rules exist in the config.
// Adds CN direct, ads block, private IP direct rules before any existing catch-all rule.
// This is called when geo data is available and proxyAll is false.
func EnsureGeoRoutingRules(configJSON []byte) ([]byte, error) {
	var config map[string]interface{}
	if err := json.Unmarshal(configJSON, &config); err != nil {
		return configJSON, err
	}

	routing, _ := config["routing"].(map[string]interface{})
	if routing == nil {
		routing = map[string]interface{}{
			"domainStrategy": "IPIfNonMatch",
		}
	}
	if _, ok := routing["domainStrategy"]; !ok {
		routing["domainStrategy"] = "IPIfNonMatch"
	}

	rules, _ := routing["rules"].([]interface{})

	// Check if geo rules already exist
	for _, r := range rules {
		rule, ok := r.(map[string]interface{})
		if !ok {
			continue
		}
		if hasGeoReference(rule) {
			return configJSON, nil
		}
	}

	// Build geo rules to prepend (order matters: block → CN direct → private direct)
	geoRules := []interface{}{
		map[string]interface{}{
			"type":        "field",
			"domain":      []interface{}{"geosite:category-ads-all"},
			"outboundTag": "block",
		},
		map[string]interface{}{
			"type":        "field",
			"domain":      []interface{}{"geosite:cn"},
			"outboundTag": "direct",
		},
		map[string]interface{}{
			"type":        "field",
			"ip":          []interface{}{"geoip:cn"},
			"outboundTag": "direct",
		},
		map[string]interface{}{
			"type":        "field",
			"ip":          []interface{}{"geoip:private"},
			"outboundTag": "direct",
		},
	}

	// Prepend geo rules before existing rules (catch-all balancer rule should be last)
	rules = append(geoRules, rules...)
	routing["rules"] = rules
	config["routing"] = routing

	return json.Marshal(config)
}
