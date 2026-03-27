package v2ray

import "testing"

func TestVConfigStoreEffectivePortFallsBackToGlobalPort(t *testing.T) {
	store := &VConfigStore{
		URLs: []URLEntry{
			{URL: "https://example.com/a"},
			{URL: "https://example.com/b", Port: 10908},
		},
		Port: 20808,
	}

	port, err := store.EffectivePort(0)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if port != 20808 {
		t.Fatalf("expected fallback port 20808, got %d", port)
	}

	port, err = store.EffectivePort(1)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if port != 10908 {
		t.Fatalf("expected entry port 10908, got %d", port)
	}
}

func TestVConfigStoreEffectivePortRejectsOutOfRangeIndex(t *testing.T) {
	store := &VConfigStore{
		URLs: []URLEntry{{URL: "https://example.com/a"}},
		Port: DefaultInboundPort,
	}

	if _, err := store.EffectivePort(3); err == nil {
		t.Fatal("expected out-of-range error, got nil")
	}
}

func TestVConfigStoreSetEntryPort(t *testing.T) {
	store := &VConfigStore{
		URLs: []URLEntry{{URL: "https://example.com/a"}},
		Port: DefaultInboundPort,
	}

	if err := store.SetEntryPort(0, 10908); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	port, err := store.EffectivePort(0)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if port != 10908 {
		t.Fatalf("expected entry port 10908, got %d", port)
	}
}

func TestVConfigStoreSetEntryPortRejectsInvalidPort(t *testing.T) {
	store := &VConfigStore{
		URLs: []URLEntry{{URL: "https://example.com/a"}},
		Port: DefaultInboundPort,
	}

	if err := store.SetEntryPort(0, 0); err == nil {
		t.Fatal("expected invalid port error, got nil")
	}
	if err := store.SetEntryPort(0, 70000); err == nil {
		t.Fatal("expected invalid port error, got nil")
	}
}
