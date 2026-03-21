package v2ray

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"
)

const (
	// Default download URLs (Loyalsoldier/v2ray-rules-dat, daily updated, 19k+ stars)
	DefaultGeoIPURL   = "https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download/geoip.dat"
	DefaultGeoSiteURL = "https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download/geosite.dat"

	// How often to auto-update geo data
	GeoDataMaxAge = 7 * 24 * time.Hour // 7 days

	geoIPFileName   = "geoip.dat"
	geoSiteFileName = "geosite.dat"
	geoTimestamp     = ".geo_updated" // timestamp file to track last update
)

// GeoDataConfig holds configuration for geo data management.
type GeoDataConfig struct {
	GeoIPURL   string // override download URL for geoip.dat
	GeoSiteURL string // override download URL for geosite.dat
	DataDir    string // directory to store geo data files
	MaxAge     time.Duration // max age before auto-update
}

// GeoDataManager manages downloading, caching and updating geoip.dat and geosite.dat.
type GeoDataManager struct {
	mu     sync.Mutex
	config GeoDataConfig
}

// NewGeoDataManager creates a new manager with the given config.
// Empty fields use defaults.
func NewGeoDataManager(cfg GeoDataConfig) *GeoDataManager {
	if cfg.GeoIPURL == "" {
		cfg.GeoIPURL = DefaultGeoIPURL
	}
	if cfg.GeoSiteURL == "" {
		cfg.GeoSiteURL = DefaultGeoSiteURL
	}
	if cfg.DataDir == "" {
		cfg.DataDir = DefaultGeoDataDir()
	}
	if cfg.MaxAge == 0 {
		cfg.MaxAge = GeoDataMaxAge
	}
	return &GeoDataManager{config: cfg}
}

// DefaultGeoDataDir returns ~/.netmie/ (or /etc/netmie/ as fallback).
func DefaultGeoDataDir() string {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return "/etc/netmie"
	}
	return filepath.Join(homeDir, ".netmie")
}

// GetDataDir returns the directory where geo files are stored.
func (m *GeoDataManager) GetDataDir() string {
	return m.config.DataDir
}

// EnsureReady checks if geo data exists and is fresh. Downloads if missing or stale.
// Returns nil if data is ready to use.
func (m *GeoDataManager) EnsureReady() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.isDataFresh() {
		log.Debug("Geo data is up to date")
		return nil
	}

	log.Info("Geo data missing or stale, downloading...")
	return m.downloadAll(nil)
}

// ForceUpdate forces a re-download of both geo data files.
func (m *GeoDataManager) ForceUpdate() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	log.Info("Force updating geo data...")
	return m.downloadAll(nil)
}

// DownloadViaProxy downloads geo data through a local HTTP proxy.
// proxyAddr should be like "http://127.0.0.1:10808".
func (m *GeoDataManager) DownloadViaProxy(proxyAddr string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	proxyURL, err := url.Parse(proxyAddr)
	if err != nil {
		return fmt.Errorf("invalid proxy address: %w", err)
	}

	transport := &http.Transport{
		Proxy: http.ProxyURL(proxyURL),
	}

	return m.downloadAll(transport)
}

// IsAvailable checks if both geo files exist (regardless of age).
func (m *GeoDataManager) IsAvailable() bool {
	geoIPPath := filepath.Join(m.config.DataDir, geoIPFileName)
	geoSitePath := filepath.Join(m.config.DataDir, geoSiteFileName)

	if _, err := os.Stat(geoIPPath); os.IsNotExist(err) {
		return false
	}
	if _, err := os.Stat(geoSitePath); os.IsNotExist(err) {
		return false
	}
	return true
}

// LastUpdated returns when geo data was last updated.
// Returns zero time if never updated.
func (m *GeoDataManager) LastUpdated() time.Time {
	tsPath := filepath.Join(m.config.DataDir, geoTimestamp)
	info, err := os.Stat(tsPath)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

// NeedsUpdate returns true if geo data is missing or stale.
func (m *GeoDataManager) NeedsUpdate() bool {
	return !m.isDataFresh()
}

// isDataFresh checks if both files exist and timestamp is within MaxAge.
func (m *GeoDataManager) isDataFresh() bool {
	if !m.IsAvailable() {
		return false
	}

	lastUpdate := m.LastUpdated()
	if lastUpdate.IsZero() {
		return false
	}

	return time.Since(lastUpdate) < m.config.MaxAge
}

// downloadAll downloads both geoip.dat and geosite.dat.
// transport can be nil for direct download, or set for proxy download.
func (m *GeoDataManager) downloadAll(transport http.RoundTripper) error {
	if err := os.MkdirAll(m.config.DataDir, 0755); err != nil {
		return fmt.Errorf("failed to create geo data directory: %w", err)
	}

	// Download geoip.dat
	geoIPPath := filepath.Join(m.config.DataDir, geoIPFileName)
	log.Infof("Downloading geoip.dat from %s ...", m.config.GeoIPURL)
	if err := downloadFile(m.config.GeoIPURL, geoIPPath, transport); err != nil {
		return fmt.Errorf("failed to download geoip.dat: %w", err)
	}
	log.Infof("geoip.dat downloaded (%s)", fileSize(geoIPPath))

	// Download geosite.dat
	geoSitePath := filepath.Join(m.config.DataDir, geoSiteFileName)
	log.Infof("Downloading geosite.dat from %s ...", m.config.GeoSiteURL)
	if err := downloadFile(m.config.GeoSiteURL, geoSitePath, transport); err != nil {
		// Clean up geoip.dat if geosite download fails
		os.Remove(geoIPPath)
		return fmt.Errorf("failed to download geosite.dat: %w", err)
	}
	log.Infof("geosite.dat downloaded (%s)", fileSize(geoSitePath))

	// Write timestamp
	m.touchTimestamp()

	return nil
}

// touchTimestamp creates/updates the timestamp file.
func (m *GeoDataManager) touchTimestamp() {
	tsPath := filepath.Join(m.config.DataDir, geoTimestamp)
	if err := os.WriteFile(tsPath, []byte(time.Now().UTC().Format(time.RFC3339)), 0644); err != nil {
		log.Warnf("Failed to write geo timestamp: %v", err)
	}
}

// downloadFile downloads a URL to a local file path (atomic write via temp file).
// transport can be nil for default, or set for proxy support.
func downloadFile(url, destPath string, transport http.RoundTripper) error {
	client := &http.Client{
		Timeout:   3 * time.Minute,
		Transport: transport,
	}

	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, resp.Status)
	}

	// Write to temp file first, then rename (atomic)
	tmpPath := destPath + ".tmp"
	out, err := os.Create(tmpPath)
	if err != nil {
		return fmt.Errorf("failed to create temp file: %w", err)
	}

	_, err = io.Copy(out, resp.Body)
	out.Close()
	if err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("failed to write file: %w", err)
	}

	if err := os.Rename(tmpPath, destPath); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("failed to rename temp file: %w", err)
	}

	return nil
}

func fileSize(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return "unknown"
	}
	size := info.Size()
	switch {
	case size >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(size)/float64(1<<20))
	case size >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(size)/float64(1<<10))
	default:
		return fmt.Sprintf("%d B", size)
	}
}
