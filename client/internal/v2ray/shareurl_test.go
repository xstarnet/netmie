package v2ray

import (
	"encoding/json"
	"testing"
)

func TestParseVLESSReality(t *testing.T) {
	url := `vless://550e8400-e29b-41d4-a716-446655440000@example.com:443?encryption=none&flow=xtls-rprx-vision&security=reality&sni=www.google.com&fp=chrome&pbk=abc123publickey&sid=0a1b2c&type=tcp#MyReality`

	p, err := ParseShareURL(url)
	if err != nil {
		t.Fatalf("ParseShareURL: %v", err)
	}

	assertEqual(t, "protocol", p.Protocol, "vless")
	assertEqual(t, "address", p.Address, "example.com")
	assertIntEqual(t, "port", p.Port, 443)
	assertEqual(t, "id", p.ID, "550e8400-e29b-41d4-a716-446655440000")
	assertEqual(t, "flow", p.Flow, "xtls-rprx-vision")
	assertEqual(t, "security", p.StreamSecurity, "reality")
	assertEqual(t, "sni", p.SNI, "www.google.com")
	assertEqual(t, "fp", p.Fingerprint, "chrome")
	assertEqual(t, "pbk", p.PublicKey, "abc123publickey")
	assertEqual(t, "sid", p.ShortID, "0a1b2c")
	assertEqual(t, "network", p.Network, "tcp")
	assertEqual(t, "remarks", p.Remarks, "MyReality")

	// Convert to JSON and verify structure
	jsonBytes, err := ConvertToXrayJSON(p, "127.0.0.1", 10808)
	if err != nil {
		t.Fatalf("ConvertToXrayJSON: %v", err)
	}

	var config map[string]interface{}
	if err := json.Unmarshal(jsonBytes, &config); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}

	outbounds := config["outbounds"].([]interface{})
	proxy := outbounds[0].(map[string]interface{})
	stream := proxy["streamSettings"].(map[string]interface{})

	assertEqual(t, "stream.security", stream["security"].(string), "reality")
	reality := stream["realitySettings"].(map[string]interface{})
	assertEqual(t, "reality.publicKey", reality["publicKey"].(string), "abc123publickey")
	assertEqual(t, "reality.shortId", reality["shortId"].(string), "0a1b2c")
	assertEqual(t, "reality.serverName", reality["serverName"].(string), "www.google.com")
}

func TestParseVLESSWS(t *testing.T) {
	url := `vless://550e8400-e29b-41d4-a716-446655440000@example.com:443?encryption=none&security=tls&type=ws&path=%2Fv2ray&host=cdn.example.com&sni=cdn.example.com#MyWS`

	p, err := ParseShareURL(url)
	if err != nil {
		t.Fatalf("ParseShareURL: %v", err)
	}

	assertEqual(t, "protocol", p.Protocol, "vless")
	assertEqual(t, "network", p.Network, "ws")
	assertEqual(t, "security", p.StreamSecurity, "tls")
	assertEqual(t, "path", p.Path, "/v2ray")
	assertEqual(t, "host", p.Host, "cdn.example.com")

	jsonBytes, err := ConvertToXrayJSON(p, "127.0.0.1", 10808)
	if err != nil {
		t.Fatalf("ConvertToXrayJSON: %v", err)
	}

	var config map[string]interface{}
	json.Unmarshal(jsonBytes, &config)
	outbounds := config["outbounds"].([]interface{})
	proxy := outbounds[0].(map[string]interface{})
	stream := proxy["streamSettings"].(map[string]interface{})

	assertEqual(t, "stream.network", stream["network"].(string), "ws")
	ws := stream["wsSettings"].(map[string]interface{})
	assertEqual(t, "ws.path", ws["path"].(string), "/v2ray")
}

func TestParseVMess(t *testing.T) {
	url := `vmess://eyJ2IjoiMiIsInBzIjoiTXlWTWVzcyIsImFkZCI6IjEuMi4zLjQiLCJwb3J0Ijo0NDMsImlkIjoiNTUwZTg0MDAtZTI5Yi00MWQ0LWE3MTYtNDQ2NjU1NDQwMDAwIiwiYWlkIjowLCJzY3kiOiJhdXRvIiwibmV0Ijoid3MiLCJ0eXBlIjoiIiwiaG9zdCI6ImV4YW1wbGUuY29tIiwicGF0aCI6Ii92MnJheSIsInRscyI6InRscyIsInNuaSI6ImV4YW1wbGUuY29tIn0=`

	p, err := ParseShareURL(url)
	if err != nil {
		t.Fatalf("ParseShareURL: %v", err)
	}

	assertEqual(t, "protocol", p.Protocol, "vmess")
	assertEqual(t, "address", p.Address, "1.2.3.4")
	assertIntEqual(t, "port", p.Port, 443)
	assertEqual(t, "id", p.ID, "550e8400-e29b-41d4-a716-446655440000")
	assertEqual(t, "network", p.Network, "ws")
	assertEqual(t, "security", p.StreamSecurity, "tls")
	assertEqual(t, "remarks", p.Remarks, "MyVMess")
}

func TestParseTrojan(t *testing.T) {
	url := `trojan://mypassword123@example.com:443?sni=example.com#MyTrojan`

	p, err := ParseShareURL(url)
	if err != nil {
		t.Fatalf("ParseShareURL: %v", err)
	}

	assertEqual(t, "protocol", p.Protocol, "trojan")
	assertEqual(t, "id", p.ID, "mypassword123")
	assertEqual(t, "address", p.Address, "example.com")
	assertIntEqual(t, "port", p.Port, 443)
	assertEqual(t, "security", p.StreamSecurity, "tls")

	jsonBytes, err := ConvertToXrayJSON(p, "127.0.0.1", 10808)
	if err != nil {
		t.Fatalf("ConvertToXrayJSON: %v", err)
	}

	var config map[string]interface{}
	json.Unmarshal(jsonBytes, &config)
	outbounds := config["outbounds"].([]interface{})
	proxy := outbounds[0].(map[string]interface{})
	assertEqual(t, "protocol", proxy["protocol"].(string), "trojan")
	settings := proxy["settings"].(map[string]interface{})
	servers := settings["servers"].([]interface{})
	server := servers[0].(map[string]interface{})
	assertEqual(t, "password", server["password"].(string), "mypassword123")
}

func TestParseShadowsocks(t *testing.T) {
	url := `ss://YWVzLTI1Ni1nY206dGVzdHBhc3M=@1.2.3.4:8388#MySS`

	p, err := ParseShareURL(url)
	if err != nil {
		t.Fatalf("ParseShareURL: %v", err)
	}

	assertEqual(t, "protocol", p.Protocol, "shadowsocks")
	assertEqual(t, "method", p.SSMethod, "aes-256-gcm")
	assertEqual(t, "password", p.SSPassword, "testpass")
	assertEqual(t, "address", p.Address, "1.2.3.4")
	assertIntEqual(t, "port", p.Port, 8388)
}

func TestParseSubscriptionContent(t *testing.T) {
	// base64 of "vless://uuid@server:443?security=tls&type=tcp#Node1\nvmess://eyJ2IjoiMiIsInBzIjoiTm9kZTIiLCJhZGQiOiIyLjMuNC41IiwicG9ydCI6NDQzLCJpZCI6InV1aWQiLCJhaWQiOjAsIm5ldCI6InRjcCIsInRscyI6IiJ9"
	content := "dmxlc3M6Ly91dWlkQHNlcnZlcjo0NDM/c2VjdXJpdHk9dGxzJnR5cGU9dGNwI05vZGUxCnZtZXNzOi8vZXlKMklqb2lNaUlzSW5Ceklqb2lUbTlrWlRJaUxDSmhaR1FpT2lJeUxqTXVOQzQxSWl3aWNHOXlkQ0k2TkRRekxDSnBaQ0k2SW5WMWFXUWlMQ0poYVdRaU9qQXNJbTVsZENJNkluUmpjQ0lzSW5Sc2N5STZJaUo5"

	items, err := ParseSubscriptionContent(content)
	if err != nil {
		t.Fatalf("ParseSubscriptionContent: %v", err)
	}

	if len(items) < 1 {
		t.Fatal("expected at least 1 item")
	}
	assertEqual(t, "first protocol", items[0].Protocol, "vless")
}

func TestIsShareURL(t *testing.T) {
	if !IsShareURL("vless://abc@server:443") {
		t.Error("should detect vless://")
	}
	if !IsShareURL("vmess://base64data") {
		t.Error("should detect vmess://")
	}
	if !IsShareURL("trojan://pass@server:443") {
		t.Error("should detect trojan://")
	}
	if !IsShareURL("ss://base64@server:443") {
		t.Error("should detect ss://")
	}
	if IsShareURL("https://example.com") {
		t.Error("should not detect https://")
	}
}

func assertEqual(t *testing.T, name, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s: got %q, want %q", name, got, want)
	}
}

func assertIntEqual(t *testing.T, name string, got, want int) {
	t.Helper()
	if got != want {
		t.Errorf("%s: got %d, want %d", name, got, want)
	}
}
