package v2ray

import (
	"encoding/json"
	"fmt"
	"strings"
)

// BuildMobileRouting owns the iOS routing policy independently of desktop geo defaults.
// In particular, subscription rules cannot silently load an advertisement database
// or leave direct exceptions enabled when the user selects proxy-all.
func BuildMobileRouting(raw []byte, proxyAll bool) ([]byte, error) {
	var config map[string]interface{}
	if err := json.Unmarshal(raw, &config); err != nil {
		return nil, err
	}
	if config == nil {
		return nil, fmt.Errorf("empty mobile proxy config")
	}
	routing, _ := config["routing"].(map[string]interface{})
	if routing == nil {
		routing = map[string]interface{}{}
	}
	target, err := mobileProxyTarget(config, routing)
	if err != nil {
		return nil, err
	}
	proxyRule := func() map[string]interface{} {
		rule := map[string]interface{}{"type": "field"}
		for key, value := range target {
			rule[key] = value
		}
		return rule
	}

	// Route the resolver itself before IP rules, avoiding recursive DNS lookups.
	dnsRule := proxyRule()
	dnsRule["inboundTag"] = []string{"xnet-dns"}
	rules := []interface{}{dnsRule}
	routing["domainStrategy"] = "AsIs"
	if !proxyAll {
		routing["domainStrategy"] = "IPOnDemand"
		rules = append(rules,
			// Domain rules include the apex and subdomains at any depth.
			map[string]interface{}{"type": "field", "domain": []string{"domain:miemie.tech"}, "outboundTag": "xnet-direct"},
			map[string]interface{}{"type": "field", "domain": []string{"geosite:cn"}, "outboundTag": "xnet-direct"},
			map[string]interface{}{"type": "field", "ip": []string{"geoip:cn", "geoip:private"}, "outboundTag": "xnet-direct"},
		)
	}
	finalRule := proxyRule()
	finalRule["network"] = "tcp,udp"
	rules = append(rules, finalRule)
	routing["rules"] = rules
	config["routing"] = routing
	// DoH travels through the selected proxy. No DNS geosite lists or ad rules
	// are inherited from a subscription, and DNS poisoning cannot force CN routing.
	config["dns"] = map[string]interface{}{
		"tag": "xnet-dns", "servers": []string{"https://1.1.1.1/dns-query"},
	}
	outbounds, _ := config["outbounds"].([]interface{})
	filtered := make([]interface{}, 0, len(outbounds)+1)
	for _, item := range outbounds {
		outbound, _ := item.(map[string]interface{})
		if outbound["tag"] != "xnet-direct" {
			filtered = append(filtered, item)
		}
	}
	if !proxyAll {
		filtered = append(filtered, map[string]interface{}{"tag": "xnet-direct", "protocol": "freedom"})
	}
	config["outbounds"] = filtered
	return json.Marshal(config)
}

func mobileProxyTarget(config, routing map[string]interface{}) (map[string]interface{}, error) {
	outbounds, _ := config["outbounds"].([]interface{})
	proxyTags := map[string]bool{}
	firstTag := ""
	for _, item := range outbounds {
		outbound, _ := item.(map[string]interface{})
		protocol, _ := outbound["protocol"].(string)
		if protocol == "" || protocol == "freedom" || protocol == "blackhole" || protocol == "dns" || protocol == "loopback" {
			continue
		}
		tag, _ := outbound["tag"].(string)
		if tag == "xnet-direct" {
			return nil, fmt.Errorf("proxy uses reserved outbound tag xnet-direct")
		}
		if tag == "" {
			return nil, fmt.Errorf("mobile proxy outbound has no tag")
		}
		proxyTags[tag] = true
		if firstTag == "" {
			firstTag = tag
		}
	}
	if firstTag == "" {
		return nil, fmt.Errorf("no proxy outbound available")
	}
	// 单节点无需均衡，多节点由客户端统一管理，不依赖订阅的 tag 命名。
	if len(proxyTags) == 1 {
		delete(routing, "balancers")
		delete(config, "observatory")
		delete(config, "burstObservatory")
		return map[string]interface{}{"outboundTag": firstTag}, nil
	}
	var selectors []string
	for _, item := range outbounds {
		outbound, _ := item.(map[string]interface{})
		tag, _ := outbound["tag"].(string)
		if proxyTags[tag] {
			selectors = append(selectors, tag)
		}
	}
	// Xray 按前缀匹配 selector，避免把直连等辅助出口混入候选节点。
	for _, item := range outbounds {
		outbound, _ := item.(map[string]interface{})
		tag, _ := outbound["tag"].(string)
		if proxyTags[tag] {
			continue
		}
		for _, selector := range selectors {
			if strings.HasPrefix(tag, selector) {
				return nil, fmt.Errorf("proxy selector %q also matches utility outbound %q", selector, tag)
			}
		}
	}
	blockedTag := "xnet-unavailable"
	for _, item := range outbounds {
		outbound, _ := item.(map[string]interface{})
		if outbound["tag"] == blockedTag {
			return nil, fmt.Errorf("subscription uses reserved outbound tag %s", blockedTag)
		}
	}
	for _, selector := range selectors {
		if strings.HasPrefix(blockedTag, selector) {
			return nil, fmt.Errorf("proxy selector %q matches reserved outbound %s", selector, blockedTag)
		}
	}
	config["outbounds"] = append(outbounds, map[string]interface{}{"tag": blockedTag, "protocol": "blackhole"})
	routing["balancers"] = []interface{}{map[string]interface{}{
		"tag": "xnet-auto", "selector": selectors,
		"strategy":    map[string]interface{}{"type": "leastPing"},
		"fallbackTag": blockedTag,
	}}
	delete(config, "burstObservatory")
	logConfig, _ := config["log"].(map[string]interface{})
	if logConfig == nil {
		logConfig = map[string]interface{}{}
	}
	logConfig["loglevel"] = "info"
	config["log"] = logConfig
	config["observatory"] = map[string]interface{}{
		"subjectSelector":   selectors,
		"probeURL":          "https://www.google.com/generate_204",
		"probeInterval":     "15s",
		"enableConcurrency": true,
	}
	return map[string]interface{}{"balancerTag": "xnet-auto"}, nil
}
