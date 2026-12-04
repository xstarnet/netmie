//go:build ios

package NetmieSDK

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/netbirdio/netbird/client/internal/v2ray"
	"github.com/netbirdio/netbird/util/crypt"
)

// SetV2RayConfig decrypts and sets the V2Ray configuration.
// encryptedConfig is a base64-encoded AES-256-GCM encrypted string.
// The decrypted JSON is written to the v2ray config file.
func (c *Client) SetV2RayConfig(encryptedConfig string) error {
	initV2RayMemory()
	fixed, err := decryptV2RayConfig(encryptedConfig)
	if err != nil {
		return err
	}
	c.connectionMutex.Lock()
	defer c.connectionMutex.Unlock()
	return c.setV2RayConfigFromJSON(fixed)
}

func decryptV2RayConfig(encryptedConfig string) ([]byte, error) {
	key := crypt.GetEmbeddedKey()
	if key == "" {
		return nil, fmt.Errorf("encryption key is empty")
	}

	cipher, err := crypt.NewFieldEncrypt(key)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize cipher: %w", err)
	}

	decrypted, err := cipher.Decrypt(encryptedConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to decrypt config: %w", err)
	}

	// Fix common type issues (e.g., port as string "443" instead of number 443)
	fixed, err := v2ray.FixConfigJSON([]byte(decrypted))
	if err != nil {
		return nil, fmt.Errorf("failed to fix config JSON: %w", err)
	}

	// Validate V2Ray config structure
	var config struct {
		Outbounds []json.RawMessage `json:"outbounds"`
	}
	if err := json.Unmarshal(fixed, &config); err != nil {
		return nil, fmt.Errorf("invalid decrypted JSON: %w", err)
	}
	if len(config.Outbounds) == 0 {
		return nil, fmt.Errorf("invalid V2Ray config: no outbounds defined")
	}

	return fixed, nil
}

// SetV2RayConfigPath sets a custom V2Ray configuration path
// This should be called with the app's container directory or App Group container path
func (c *Client) SetV2RayConfigPath(containerDir string) {
	c.v2rayConfigPath = filepath.Join(containerDir, "v2ray-config.json")
}

// SetV2RayGeoDataPath selects the immutable CN rule snapshot prepared by the app.
func (c *Client) SetV2RayGeoDataPath(directory string) {
	c.connectionMutex.Lock()
	defer c.connectionMutex.Unlock()
	c.v2rayGeoDataPath = directory
}

// GetV2RayConfig gets the V2Ray configuration
func (c *Client) GetV2RayConfig() (string, error) {
	if c.v2rayConfigPath == "" {
		c.v2rayConfigPath = c.getV2RayConfigPath()
	}

	data, err := os.ReadFile(c.v2rayConfigPath)
	if err != nil {
		return "", fmt.Errorf("failed to read config: %w", err)
	}

	return string(data), nil
}

// SetV2RayConfigFromShareURL parses a share URL (vless://, vmess://, trojan://, ss://)
// and sets it as the V2Ray configuration.
func (c *Client) SetV2RayConfigFromShareURL(shareURL string) error {
	profile, err := v2ray.ParseShareURL(shareURL)
	if err != nil {
		return fmt.Errorf("failed to parse share URL: %w", err)
	}

	configJSON, err := v2ray.ConvertToXrayJSON(profile, "127.0.0.1", 10808)
	if err != nil {
		return fmt.Errorf("failed to convert to xray config: %w", err)
	}

	return c.setV2RayConfigFromJSON(configJSON)
}

// FetchV2RaySubscription fetches a subscription URL and returns a JSON array of available nodes.
// Each node contains: index, remarks, protocol, address, port, network, security.
// Use SetV2RayConfigFromSubscriptionNode to select a node by index.
func (c *Client) FetchV2RaySubscription(subscriptionURL string) (string, error) {
	items, err := v2ray.FetchSubscription(subscriptionURL)
	if err != nil {
		return "", fmt.Errorf("failed to fetch subscription: %w", err)
	}

	type nodeInfo struct {
		Index    int    `json:"index"`
		Remarks  string `json:"remarks"`
		Protocol string `json:"protocol"`
		Address  string `json:"address"`
		Port     int    `json:"port"`
		Network  string `json:"network"`
		Security string `json:"security"`
	}

	nodes := make([]nodeInfo, len(items))
	for i, item := range items {
		nodes[i] = nodeInfo{
			Index:    i,
			Remarks:  item.Remarks,
			Protocol: item.Protocol,
			Address:  item.Address,
			Port:     item.Port,
			Network:  item.Network,
			Security: item.StreamSecurity,
		}
	}

	data, err := json.Marshal(nodes)
	if err != nil {
		return "", fmt.Errorf("failed to marshal nodes: %w", err)
	}

	// Cache the items for later selection (protected by connectionMutex)
	c.connectionMutex.Lock()
	c.subscriptionItems = items
	c.connectionMutex.Unlock()

	return string(data), nil
}

// SetV2RayConfigFromSubscriptionNode sets V2Ray config from a previously fetched
// subscription node by index. Call FetchV2RaySubscription first.
func (c *Client) SetV2RayConfigFromSubscriptionNode(nodeIndex int) error {
	c.connectionMutex.Lock()
	items := c.subscriptionItems
	c.connectionMutex.Unlock()

	if len(items) == 0 {
		return fmt.Errorf("no subscription data, call FetchV2RaySubscription first")
	}

	if nodeIndex < 0 || nodeIndex >= len(items) {
		return fmt.Errorf("node index %d out of range (0-%d)", nodeIndex, len(items)-1)
	}

	configJSON, err := v2ray.ConvertToXrayJSON(items[nodeIndex], "127.0.0.1", 10808)
	if err != nil {
		return fmt.Errorf("failed to convert to xray config: %w", err)
	}

	return c.setV2RayConfigFromJSON(configJSON)
}

// SetV2RayConfigFromAllNodes sets V2Ray config using ALL previously fetched subscription
// nodes with a balancer (leastPing strategy + observatory). This enables automatic
// best-node selection and failover. Call FetchV2RaySubscription first.
func (c *Client) SetV2RayConfigFromAllNodes() error {
	c.connectionMutex.Lock()
	items := c.subscriptionItems
	c.connectionMutex.Unlock()

	if len(items) == 0 {
		return fmt.Errorf("no subscription data, call FetchV2RaySubscription first")
	}

	configJSON, err := v2ray.ConvertMultiToXrayJSON(items, "127.0.0.1", 10808)
	if err != nil {
		return fmt.Errorf("failed to convert to xray config: %w", err)
	}

	return c.setV2RayConfigFromJSON(configJSON)
}

// setV2RayConfigFromJSON writes raw JSON config to file and sets the path.
func (c *Client) setV2RayConfigFromJSON(configJSON []byte) error {
	configPath := c.getV2RayConfigPath()

	if err := os.MkdirAll(filepath.Dir(configPath), 0755); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}

	if err := os.WriteFile(configPath+".pending", configJSON, 0600); err != nil {
		return fmt.Errorf("failed to write config file: %w", err)
	}

	if err := os.Rename(configPath+".pending", configPath); err != nil {
		return err
	}
	c.v2rayConfigPath = configPath
	return nil
}

// UpdateGeoData forces a re-download of geoip.dat and geosite.dat.
// Geo data is stored alongside the V2Ray config file.
func (c *Client) UpdateGeoData() error {
	geoDir := filepath.Dir(c.getV2RayConfigPath())
	manager := v2ray.NewGeoDataManager(v2ray.GeoDataConfig{DataDir: geoDir})
	return manager.ForceUpdate()
}

// GetGeoDataStatus returns a JSON string with geo data status info.
func (c *Client) GetGeoDataStatus() string {
	geoDir := filepath.Dir(c.getV2RayConfigPath())
	manager := v2ray.NewGeoDataManager(v2ray.GeoDataConfig{DataDir: geoDir})

	status := map[string]interface{}{
		"available": manager.IsAvailable(),
		"directory": geoDir,
	}
	if last := manager.LastUpdated(); !last.IsZero() {
		status["lastUpdated"] = last.Format("2006-01-02T15:04:05Z")
	}

	data, _ := json.Marshal(status)
	return string(data)
}

// getV2RayConfigPath returns the default config path for iOS
func (c *Client) getV2RayConfigPath() string {
	// If custom path is set, use it
	if c.v2rayConfigPath != "" {
		return c.v2rayConfigPath
	}

	// Fallback to Documents directory
	// Production apps should use SetV2RayConfigPath with App Group container
	if homeDir := os.Getenv("HOME"); homeDir != "" {
		return filepath.Join(homeDir, "Documents", "v2ray-config.json")
	}

	// Last resort fallback
	return filepath.Join("/tmp", "v2ray-config.json")
}
