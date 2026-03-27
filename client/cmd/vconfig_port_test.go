package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netbirdio/netbird/client/internal/v2ray"
)

func TestVConfigPortSetsPortForIndexedURL(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	store := &v2ray.VConfigStore{
		URLs: []v2ray.URLEntry{
			{URL: "https://example.com/a", Remarks: "first"},
			{URL: "https://example.com/b", Remarks: "second"},
		},
		ActiveIndex: 0,
		RouteMode:   "auto",
		Host:        v2ray.DefaultInboundHost,
		Port:        v2ray.DefaultInboundPort,
	}
	if err := writeVConfigStoreFixture(store); err != nil {
		t.Fatalf("failed to write store fixture: %v", err)
	}

	rootCmd.SetOut(bytes.NewBuffer(nil))
	rootCmd.SetErr(bytes.NewBuffer(nil))
	rootCmd.SetArgs([]string{"vconfig", "port", "1", "10908"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	updated, err := v2ray.LoadStore(v2ray.DefaultStorePath())
	if err != nil {
		t.Fatalf("failed to load updated store: %v", err)
	}
	if updated.URLs[1].Port != 10908 {
		t.Fatalf("expected entry 1 port 10908, got %d", updated.URLs[1].Port)
	}
}

func TestVConfigPortForActiveEntryDoesNotApplyImmediately(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	store := &v2ray.VConfigStore{
		URLs: []v2ray.URLEntry{
			{
				URL:     "vless://550e8400-e29b-41d4-a716-446655440000@example.com:443?encryption=none&security=tls&type=ws&path=%2Fv2ray&host=cdn.example.com&sni=cdn.example.com#MyWS",
				Remarks: "active",
				Type:    "share",
			},
		},
		ActiveIndex: 0,
		RouteMode:   "auto",
		Host:        v2ray.DefaultInboundHost,
		Port:        v2ray.DefaultInboundPort,
	}
	if err := writeVConfigStoreFixture(store); err != nil {
		t.Fatalf("failed to write store fixture: %v", err)
	}

	var out bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetErr(bytes.NewBuffer(nil))
	rootCmd.SetArgs([]string{"vconfig", "port", "0", "10908"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	updated, err := v2ray.LoadStore(v2ray.DefaultStorePath())
	if err != nil {
		t.Fatalf("failed to load updated store: %v", err)
	}
	if updated.URLs[0].Port != 10908 {
		t.Fatalf("expected entry 0 port 10908, got %d", updated.URLs[0].Port)
	}
	if !strings.Contains(out.String(), "Change will take effect on next vup") {
		t.Fatalf("expected deferred-apply message, got:\n%s", out.String())
	}
}

func TestVConfigLsShowsEffectivePerURLPort(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	store := &v2ray.VConfigStore{
		URLs: []v2ray.URLEntry{
			{URL: "https://example.com/a", Remarks: "first", Type: "encrypted", Port: 10908},
			{URL: "https://example.com/b", Remarks: "second", Type: "encrypted"},
		},
		ActiveIndex: 0,
		RouteMode:   "auto",
		Host:        v2ray.DefaultInboundHost,
		Port:        10808,
	}
	if err := writeVConfigStoreFixture(store); err != nil {
		t.Fatalf("failed to write store fixture: %v", err)
	}

	var out bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetErr(bytes.NewBuffer(nil))
	rootCmd.SetArgs([]string{"vconfig", "ls"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	output := out.String()
	if !strings.Contains(output, "port=10908") {
		t.Fatalf("expected entry-specific port in output, got:\n%s", output)
	}
	if !strings.Contains(output, "port=10808 (global)") {
		t.Fatalf("expected global fallback port in output, got:\n%s", output)
	}
}

func writeVConfigStoreFixture(store *v2ray.VConfigStore) error {
	path := v2ray.DefaultStorePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}

	data, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		return err
	}

	return os.WriteFile(path, data, 0o644)
}
