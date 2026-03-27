package v2ray

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// URLEntry represents a saved proxy URL entry.
type URLEntry struct {
	URL       string    `json:"url"`
	Type      string    `json:"type"`    // "share", "subscription", "encrypted"
	Remarks   string    `json:"remarks"` // display name
	AddedAt   time.Time `json:"added_at"`
	NodeIndex int       `json:"node_index,omitempty"` // for subscription: which node
	AllNodes  bool      `json:"all_nodes,omitempty"`  // for subscription: use all nodes with balancer
	Port      int       `json:"port,omitempty"`       // optional inbound HTTP proxy port override
}

// VConfigStore manages the persistent URL list and settings.
type VConfigStore struct {
	URLs        []URLEntry `json:"urls"`
	ActiveIndex int        `json:"active_index"`
	RouteMode   string     `json:"route_mode"` // "auto" or "all"
	Host        string     `json:"host"`
	Port        int        `json:"port"`
	path        string
}

// DefaultStorePath returns the default store file path (~/.netmie/vconfig-store.json).
func DefaultStorePath() string {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return "/tmp/netmie-vconfig-store.json"
	}
	return filepath.Join(homeDir, ".netmie", "vconfig-store.json")
}

// LoadStore loads the store from disk, or returns a new empty store if file doesn't exist.
func LoadStore(path string) (*VConfigStore, error) {
	store := &VConfigStore{
		RouteMode: "auto",
		Host:      DefaultInboundHost,
		Port:      DefaultInboundPort,
		path:      path,
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return store, nil
		}
		return nil, fmt.Errorf("failed to read store: %w", err)
	}

	if err := json.Unmarshal(data, store); err != nil {
		return nil, fmt.Errorf("failed to parse store: %w", err)
	}
	store.path = path

	// Ensure defaults
	if store.RouteMode == "" {
		store.RouteMode = "auto"
	}
	if store.Host == "" {
		store.Host = DefaultInboundHost
	}
	if store.Port == 0 {
		store.Port = DefaultInboundPort
	}

	return store, nil
}

// Save writes the store to disk.
func (s *VConfigStore) Save() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0755); err != nil {
		return fmt.Errorf("failed to create store directory: %w", err)
	}

	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal store: %w", err)
	}

	return os.WriteFile(s.path, data, 0644)
}

// Add adds a URL entry to the store.
func (s *VConfigStore) Add(url, urlType, remarks string, nodeIndex int, allNodes bool) int {
	entry := URLEntry{
		URL:       url,
		Type:      urlType,
		Remarks:   remarks,
		AddedAt:   time.Now(),
		NodeIndex: nodeIndex,
		AllNodes:  allNodes,
	}
	s.URLs = append(s.URLs, entry)
	idx := len(s.URLs) - 1

	// Auto-activate if this is the first entry
	if len(s.URLs) == 1 {
		s.ActiveIndex = 0
	}

	return idx
}

// Remove removes a URL entry by index.
func (s *VConfigStore) Remove(index int) error {
	if index < 0 || index >= len(s.URLs) {
		return fmt.Errorf("index %d out of range (0-%d)", index, len(s.URLs)-1)
	}

	s.URLs = append(s.URLs[:index], s.URLs[index+1:]...)

	// Adjust active index
	if len(s.URLs) == 0 {
		s.ActiveIndex = 0
	} else if index == s.ActiveIndex {
		// Deleted the active entry, fall back to 0
		s.ActiveIndex = 0
	} else if index < s.ActiveIndex {
		s.ActiveIndex--
	}

	return nil
}

// SetActive sets the active URL index.
func (s *VConfigStore) SetActive(index int) error {
	if len(s.URLs) == 0 {
		return fmt.Errorf("no URLs in store")
	}
	if index < 0 || index >= len(s.URLs) {
		return fmt.Errorf("index %d out of range (0-%d)", index, len(s.URLs)-1)
	}
	s.ActiveIndex = index
	return nil
}

// GetActive returns the active URL entry, or nil if store is empty.
func (s *VConfigStore) GetActive() *URLEntry {
	if len(s.URLs) == 0 {
		return nil
	}
	if s.ActiveIndex < 0 || s.ActiveIndex >= len(s.URLs) {
		s.ActiveIndex = 0
	}
	entry := s.URLs[s.ActiveIndex]
	return &entry
}

// SetRouteMode sets the route mode ("auto" or "all").
func (s *VConfigStore) SetRouteMode(mode string) error {
	if mode != "auto" && mode != "all" {
		return fmt.Errorf("invalid route mode %q, must be \"auto\" or \"all\"", mode)
	}
	s.RouteMode = mode
	return nil
}

// SetEntryPort sets the inbound proxy port for a specific URL entry.
func (s *VConfigStore) SetEntryPort(index int, port int) error {
	if index < 0 || index >= len(s.URLs) {
		return fmt.Errorf("index %d out of range (0-%d)", index, len(s.URLs)-1)
	}
	if port < 1 || port > 65535 {
		return fmt.Errorf("invalid port %d, must be between 1 and 65535", port)
	}

	s.URLs[index].Port = port
	return nil
}

// EffectivePort returns the effective inbound port for a URL entry.
// It falls back to the store-level port when the entry has no override.
func (s *VConfigStore) EffectivePort(index int) (int, error) {
	if index < 0 || index >= len(s.URLs) {
		return 0, fmt.Errorf("index %d out of range (0-%d)", index, len(s.URLs)-1)
	}

	if s.URLs[index].Port > 0 {
		return s.URLs[index].Port, nil
	}
	if s.Port > 0 {
		return s.Port, nil
	}
	return DefaultInboundPort, nil
}

// IsEmpty returns true if the store has no URLs.
func (s *VConfigStore) IsEmpty() bool {
	return len(s.URLs) == 0
}

// DetectURLType detects the type of URL: "share", "subscription", or "encrypted".
func DetectURLType(url string) string {
	if IsShareURL(url) {
		return "share"
	}
	if IsSubscriptionURL(url) {
		return "subscription"
	}
	return "encrypted"
}

// ExtractRemarks extracts a display name from the URL.
// For share URLs, it parses the fragment. For others, uses the hostname.
func ExtractRemarks(rawURL, urlType string) string {
	if urlType == "share" {
		p, err := ParseShareURL(rawURL)
		if err == nil && p.Remarks != "" {
			return p.Remarks
		}
	}
	return rawURL
}
