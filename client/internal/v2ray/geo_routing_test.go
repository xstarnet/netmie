package v2ray

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestGeoRoutingWithBalancer simulates the iOS flow:
// encrypted API config → FixConfigJSON (dedup + balancer) → EnsureGeoRoutingRules → engine start
func TestGeoRoutingWithBalancer(t *testing.T) {
	// Simulate gateway config: multiple vmess outbounds with same tag "proxy"
	gatewayConfig := map[string]interface{}{
		"outbounds": []interface{}{
			map[string]interface{}{
				"tag":      "proxy",
				"protocol": "vmess",
				"settings": map[string]interface{}{
					"vnext": []interface{}{
						map[string]interface{}{
							"address": "93.179.100.92",
							"port":    17893,
							"users": []interface{}{
								map[string]interface{}{
									"id":      "f594098a-b1e0-48f2-8841-dde1a030cc60",
									"alterId": 0,
								},
							},
						},
					},
				},
			},
			map[string]interface{}{
				"tag":      "proxy",
				"protocol": "vmess",
				"settings": map[string]interface{}{
					"vnext": []interface{}{
						map[string]interface{}{
							"address": "23.106.140.79",
							"port":    17893,
							"users": []interface{}{
								map[string]interface{}{
									"id":      "f594098a-b1e0-48f2-8841-dde1a030cc60",
									"alterId": 0,
								},
							},
						},
					},
				},
			},
		},
	}

	rawJSON, err := json.Marshal(gatewayConfig)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	// Step 1: FixConfigJSON (dedup tags + add balancer + observatory)
	fixed, err := FixConfigJSON(rawJSON)
	if err != nil {
		t.Fatalf("FixConfigJSON: %v", err)
	}
	t.Logf("After FixConfigJSON:\n%s", prettyJSON(t, fixed))

	// Step 2: EnsureGeoRoutingRules (add geo rules for smart routing)
	withGeo, err := EnsureGeoRoutingRules(fixed)
	if err != nil {
		t.Fatalf("EnsureGeoRoutingRules: %v", err)
	}
	t.Logf("After EnsureGeoRoutingRules:\n%s", prettyJSON(t, withGeo))

	// Step 2.5: Change inbound port to avoid conflicts
	var configMap map[string]interface{}
	if err := json.Unmarshal(withGeo, &configMap); err != nil {
		t.Fatalf("unmarshal geo config: %v", err)
	}
	if inbounds, ok := configMap["inbounds"].([]interface{}); ok && len(inbounds) > 0 {
		if ib, ok := inbounds[0].(map[string]interface{}); ok {
			ib["port"] = 19808
		}
	}
	withGeo, err = json.Marshal(configMap)
	if err != nil {
		t.Fatalf("marshal updated geo config: %v", err)
	}

	// Step 3: Write config to temp file and start engine
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "v2ray-config.json")
	if err := os.WriteFile(configPath, withGeo, 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	// Check if geo data is available (skip geo test if not)
	geoManager := NewGeoDataManager(GeoDataConfig{})
	if !geoManager.IsAvailable() {
		t.Log("Geo data not available, testing without geo rules")
		// Strip geo rules to test basic startup
		stripped, err := StripGeoRoutingRules(withGeo)
		if err != nil {
			t.Fatalf("StripGeoRoutingRules: %v", err)
		}
		if err := os.WriteFile(configPath, stripped, 0644); err != nil {
			t.Fatalf("write stripped config: %v", err)
		}
		t.Logf("After StripGeoRoutingRules:\n%s", prettyJSON(t, stripped))
	} else {
		t.Log("Geo data available, testing with geo routing rules")
		t.Setenv("XRAY_LOCATION_ASSET", geoManager.GetDataDir())
	}

	engine := NewEngineWithMode(configPath, ModeProxy)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	err = engine.Start(ctx)
	if err != nil {
		t.Fatalf("engine.Start failed: %v", err)
	}
	t.Log("Engine started successfully!")

	// Give observatory a moment
	time.Sleep(2 * time.Second)

	info := engine.GetStatusInfo()
	t.Logf("Status: %v", info)

	if err := engine.Stop(); err != nil {
		t.Fatalf("engine.Stop: %v", err)
	}
	t.Log("Engine stopped successfully")
}

func prettyJSON(t *testing.T, data []byte) string {
	var v interface{}
	if err := json.Unmarshal(data, &v); err != nil {
		return string(data)
	}
	pretty, _ := json.MarshalIndent(v, "", "  ")
	return string(pretty)
}

// TestEnsureGeoRoutingRulesIdempotent verifies geo rules aren't added twice
func TestEnsureGeoRoutingRulesIdempotent(t *testing.T) {
	config := `{"routing":{"rules":[{"type":"field","domain":["geosite:cn"],"outboundTag":"direct"},{"type":"field","balancerTag":"proxy-balancer","network":"tcp,udp"}]}}`
	result, err := EnsureGeoRoutingRules([]byte(config))
	if err != nil {
		t.Fatalf("EnsureGeoRoutingRules: %v", err)
	}

	var parsed map[string]interface{}
	if err := json.Unmarshal(result, &parsed); err != nil {
		t.Fatalf("unmarshal result: %v", err)
	}
	routing := parsed["routing"].(map[string]interface{})
	rules := routing["rules"].([]interface{})

	// Should still be 2 rules, not 6 (no duplicates added)
	if len(rules) != 2 {
		t.Errorf("expected 2 rules (no duplicates), got %d", len(rules))
	}
	t.Log(string(result))
}
