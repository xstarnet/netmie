package v2ray

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestConvertMultiToXrayJSON_SingleNode(t *testing.T) {
	items := []*ProfileItem{
		{
			Protocol: "vmess",
			Address:  "server1.example.com",
			Port:     443,
			ID:       "uuid-1",
			Network:  "ws",
			Remarks:  "Node 1",
		},
	}

	jsonBytes, err := ConvertMultiToXrayJSON(items, "127.0.0.1", 10808)
	if err != nil {
		t.Fatalf("ConvertMultiToXrayJSON: %v", err)
	}

	var config map[string]interface{}
	if err := json.Unmarshal(jsonBytes, &config); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}

	// Single node: should have "proxy" tag, no balancer, no observatory
	outbounds := config["outbounds"].([]interface{})
	firstOB := outbounds[0].(map[string]interface{})
	if firstOB["tag"] != "proxy" {
		t.Errorf("single node outbound tag = %v, want proxy", firstOB["tag"])
	}

	if _, ok := config["observatory"]; ok {
		t.Error("single node should not have observatory")
	}

	routing := config["routing"].(map[string]interface{})
	if _, ok := routing["balancers"]; ok {
		t.Error("single node should not have balancers")
	}
}

func TestConvertMultiToXrayJSON_MultiNode(t *testing.T) {
	items := []*ProfileItem{
		{
			Protocol: "vmess",
			Address:  "server1.example.com",
			Port:     443,
			ID:       "uuid-1",
			Network:  "ws",
			Remarks:  "Node 1",
		},
		{
			Protocol: "vmess",
			Address:  "server2.example.com",
			Port:     443,
			ID:       "uuid-2",
			Network:  "tcp",
			Remarks:  "Node 2",
		},
		{
			Protocol: "vless",
			Address:  "server3.example.com",
			Port:     443,
			ID:       "uuid-3",
			Network:  "grpc",
			Remarks:  "Node 3",
		},
	}

	jsonBytes, err := ConvertMultiToXrayJSON(items, "127.0.0.1", 10808)
	if err != nil {
		t.Fatalf("ConvertMultiToXrayJSON: %v", err)
	}

	var config map[string]interface{}
	if err := json.Unmarshal(jsonBytes, &config); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}

	// Check outbounds: proxy-0, proxy-1, proxy-2, direct, block
	outbounds := config["outbounds"].([]interface{})
	if len(outbounds) != 5 {
		t.Fatalf("expected 5 outbounds, got %d", len(outbounds))
	}

	for i := 0; i < 3; i++ {
		ob := outbounds[i].(map[string]interface{})
		expectedTag := "proxy-" + string(rune('0'+i))
		if ob["tag"] != expectedTag {
			t.Errorf("outbound[%d] tag = %v, want %s", i, ob["tag"], expectedTag)
		}
	}

	// Check direct and block
	directOB := outbounds[3].(map[string]interface{})
	if directOB["tag"] != "direct" {
		t.Errorf("outbound[3] tag = %v, want direct", directOB["tag"])
	}
	blockOB := outbounds[4].(map[string]interface{})
	if blockOB["tag"] != "block" {
		t.Errorf("outbound[4] tag = %v, want block", blockOB["tag"])
	}

	// Check observatory
	observatory, ok := config["observatory"].(map[string]interface{})
	if !ok {
		t.Fatal("multi-node should have observatory")
	}
	subjects := observatory["subjectSelector"].([]interface{})
	if len(subjects) != 1 || subjects[0] != "proxy-" {
		t.Errorf("observatory subjectSelector = %v, want [proxy-]", subjects)
	}

	// Check balancer in routing
	routing := config["routing"].(map[string]interface{})
	balancers, ok := routing["balancers"].([]interface{})
	if !ok || len(balancers) != 1 {
		t.Fatal("multi-node should have exactly 1 balancer")
	}
	bal := balancers[0].(map[string]interface{})
	if bal["tag"] != "proxy-balancer" {
		t.Errorf("balancer tag = %v, want proxy-balancer", bal["tag"])
	}
	strategy := bal["strategy"].(map[string]interface{})
	if strategy["type"] != "leastPing" {
		t.Errorf("balancer strategy = %v, want leastPing", strategy["type"])
	}

	// Check that routing rules contain a balancerTag rule
	rules := routing["rules"].([]interface{})
	hasBalancerRule := false
	for _, r := range rules {
		rule := r.(map[string]interface{})
		if bTag, ok := rule["balancerTag"].(string); ok && bTag == "proxy-balancer" {
			hasBalancerRule = true
		}
	}
	if !hasBalancerRule {
		t.Error("routing rules should have a balancerTag rule pointing to proxy-balancer")
	}
}

func TestFixDuplicateOutboundTags_Rename(t *testing.T) {
	// Simulate server returning multiple outbounds with same "proxy" tag
	configJSON := `{
		"outbounds": [
			{"tag": "proxy", "protocol": "vmess", "settings": {"vnext": [{"address": "s1.com", "port": 443}]}},
			{"tag": "proxy", "protocol": "vmess", "settings": {"vnext": [{"address": "s2.com", "port": 443}]}},
			{"tag": "proxy", "protocol": "vmess", "settings": {"vnext": [{"address": "s3.com", "port": 443}]}},
			{"tag": "direct", "protocol": "freedom"},
			{"tag": "block", "protocol": "blackhole"}
		],
		"routing": {
			"rules": [
				{"type": "field", "domain": ["geosite:cn"], "outboundTag": "direct"}
			]
		}
	}`

	fixed, err := FixConfigJSON([]byte(configJSON))
	if err != nil {
		t.Fatalf("FixConfigJSON: %v", err)
	}

	var config map[string]interface{}
	if err := json.Unmarshal(fixed, &config); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}

	// All 5 outbounds should be preserved (3 renamed proxy + direct + block)
	outbounds := config["outbounds"].([]interface{})
	if len(outbounds) != 5 {
		t.Fatalf("expected 5 outbounds (3 renamed + direct + block), got %d", len(outbounds))
	}

	// Check that proxy tags are renamed to proxy-0, proxy-1, proxy-2
	tags := make([]string, len(outbounds))
	for i, ob := range outbounds {
		m := ob.(map[string]interface{})
		tags[i], _ = m["tag"].(string)
	}

	proxyCount := 0
	for _, tag := range tags {
		if strings.HasPrefix(tag, "proxy-") && tag != "proxy-balancer" {
			proxyCount++
		}
	}
	if proxyCount != 3 {
		t.Errorf("expected 3 proxy-N tags, got %d (tags: %v)", proxyCount, tags)
	}

	// Check that observatory was added
	if _, ok := config["observatory"]; !ok {
		t.Error("expected observatory to be added for duplicate outbounds")
	}

	// Check that balancer was added in routing
	routing := config["routing"].(map[string]interface{})
	if _, ok := routing["balancers"]; !ok {
		t.Error("expected balancers to be added in routing")
	}
}

// TestFixConfigJSON_GatewayFormat simulates the exact format returned by the gateway
// encrypted API: multiple outbounds all tagged "proxy", no routing, no inbounds.
func TestFixConfigJSON_GatewayFormat(t *testing.T) {
	// This is what the gateway returns (after decryption):
	// - Multiple vmess outbounds with same "proxy" tag
	// - Port as string (common gateway issue)
	// - No inbounds, no routing, no direct/block
	gatewayJSON := `{
		"outbounds": [
			{
				"protocol": "vmess",
				"settings": {
					"vnext": [{"address": "node1.example.com", "port": "443", "users": [{"id": "uuid-1", "alterId": 0}]}]
				},
				"tag": "proxy"
			},
			{
				"protocol": "vmess",
				"settings": {
					"vnext": [{"address": "node2.example.com", "port": "443", "users": [{"id": "uuid-2", "alterId": 0}]}]
				},
				"tag": "proxy"
			},
			{
				"protocol": "vmess",
				"settings": {
					"vnext": [{"address": "node3.example.com", "port": "443", "users": [{"id": "uuid-3", "alterId": 0}]}]
				},
				"tag": "proxy"
			}
		],
		"timestamp": 1234567890
	}`

	fixed, err := FixConfigJSON([]byte(gatewayJSON))
	if err != nil {
		t.Fatalf("FixConfigJSON: %v", err)
	}

	var config map[string]interface{}
	if err := json.Unmarshal(fixed, &config); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}

	outbounds := config["outbounds"].([]interface{})

	// Should have: proxy-0, proxy-1, proxy-2, direct, block = 5 total
	if len(outbounds) != 5 {
		tags := make([]string, len(outbounds))
		for i, ob := range outbounds {
			m := ob.(map[string]interface{})
			tags[i], _ = m["tag"].(string)
		}
		t.Fatalf("expected 5 outbounds, got %d: %v", len(outbounds), tags)
	}

	// Verify proxy outbounds are renamed and ports are fixed
	for i := 0; i < 3; i++ {
		ob := outbounds[i].(map[string]interface{})
		expectedTag := fmt.Sprintf("proxy-%d", i)
		if ob["tag"] != expectedTag {
			t.Errorf("outbound[%d] tag = %v, want %s", i, ob["tag"], expectedTag)
		}

		// Port should be fixed from string "443" to number 443
		settings := ob["settings"].(map[string]interface{})
		vnext := settings["vnext"].([]interface{})
		server := vnext[0].(map[string]interface{})
		port, ok := server["port"].(float64)
		if !ok {
			t.Errorf("outbound[%d] port should be number, got %T", i, server["port"])
		} else if int(port) != 443 {
			t.Errorf("outbound[%d] port = %v, want 443", i, port)
		}
	}

	// Verify inbounds were added
	inbounds, ok := config["inbounds"].([]interface{})
	if !ok || len(inbounds) == 0 {
		t.Error("expected default inbounds to be added")
	}

	// Verify balancer and observatory exist
	if _, ok := config["observatory"]; !ok {
		t.Error("expected observatory for multi-node gateway config")
	}

	routing, ok := config["routing"].(map[string]interface{})
	if !ok {
		t.Fatal("expected routing to be added")
	}
	if _, ok := routing["balancers"]; !ok {
		t.Error("expected balancers in routing")
	}
}

func TestConvertMultiToXrayJSON_Empty(t *testing.T) {
	_, err := ConvertMultiToXrayJSON(nil, "", 0)
	if err == nil {
		t.Error("expected error for nil items")
	}
	_, err = ConvertMultiToXrayJSON([]*ProfileItem{}, "", 0)
	if err == nil {
		t.Error("expected error for empty items")
	}
}
