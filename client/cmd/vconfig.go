package cmd

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/netbirdio/netbird/client/internal/v2ray"
	"github.com/netbirdio/netbird/client/proto"
)

var vconfigCmd = &cobra.Command{
	Use:   "vconfig",
	Short: "Manage V2Ray proxy configuration",
	Long: `Manage V2Ray proxy configuration with subcommands:

  vconfig add <url>          Add a proxy URL (share link, subscription, or encrypted API)
  vconfig ls                 List all saved URLs
  vconfig use <index>        Switch to a URL by index
  vconfig remove <index>     Remove a URL by index
  vconfig port <index> <p>   Set inbound proxy port for a URL
  vconfig route <auto|all>   Set routing mode (auto=split, all=proxy all)
  vconfig geo update         Update geo data (geoip/geosite)`,
}

// loadVConfigStore loads the store from the default path.
func loadVConfigStore() (*v2ray.VConfigStore, error) {
	return v2ray.LoadStore(v2ray.DefaultStorePath())
}

func effectiveEntryPort(store *v2ray.VConfigStore, index int) (int, error) {
	return store.EffectivePort(index)
}

// applyConfig writes config to temp file and sends to daemon via gRPC.
func applyConfig(cmd *cobra.Command, configJSON []byte, routeMode string) error {
	tempFile, err := os.CreateTemp("", "netmie-config-*.json")
	if err != nil {
		return fmt.Errorf("failed to create temp file: %w", err)
	}
	defer os.Remove(tempFile.Name())

	if _, err := tempFile.Write(configJSON); err != nil {
		tempFile.Close()
		return fmt.Errorf("failed to write config: %w", err)
	}
	tempFile.Close()

	conn, err := DialClientGRPCServer(cmd.Context(), daemonAddr)
	if err != nil {
		return fmt.Errorf("failed to connect to daemon: %v\n"+
			"Make sure the daemon is running:\n"+
			"  netmie service start", err)
	}
	defer conn.Close()

	client := proto.NewDaemonServiceClient(conn)

	resp, err := client.VConfig(cmd.Context(), &proto.VConfigRequest{
		ConfigPath: tempFile.Name(),
		RouteMode:  routeMode,
	})
	if err != nil {
		return fmt.Errorf("failed to update config: %w", err)
	}

	if !resp.Success {
		return fmt.Errorf("%s", resp.Message)
	}

	return nil
}

// generateConfigFromEntry generates xray-core JSON config from a URL entry.
func generateConfigFromEntry(cmd *cobra.Command, entry *v2ray.URLEntry, host string, port int) ([]byte, error) {
	switch entry.Type {
	case "share":
		return configFromShareURL(entry.URL, host, port)
	case "subscription":
		cfg, err := configFromSubscription(cmd, entry.URL, host, port, entry.NodeIndex, entry.AllNodes)
		if err != nil {
			// Subscription failed, try encrypted API as fallback
			cmd.Printf("Subscription parse failed, trying as encrypted API...\n")
			cfg2, err2 := configFromEncryptedAPI(cmd, entry.URL, host, port)
			if err2 == nil {
				// Fix the stored type for future use
				entry.Type = "encrypted"
				return cfg2, nil
			}
			return nil, fmt.Errorf("not a valid subscription (%v) or encrypted API (%w)", err, err2)
		}
		return cfg, nil
	case "encrypted":
		return configFromEncryptedAPI(cmd, entry.URL, host, port)
	default:
		// Try auto-detect
		return configFromAny(cmd, entry.URL, host, port, entry.NodeIndex, entry.AllNodes)
	}
}

// configFromShareURL converts a share URL to xray-core JSON config.
func configFromShareURL(shareURL string, host string, port int) ([]byte, error) {
	profile, err := v2ray.ParseShareURL(shareURL)
	if err != nil {
		return nil, err
	}
	return v2ray.ConvertToXrayJSON(profile, host, port)
}

// configFromSubscription fetches subscription and converts to xray-core JSON.
func configFromSubscription(cmd *cobra.Command, url string, host string, port int, nodeIndex int, allNodes bool) ([]byte, error) {
	items, err := v2ray.FetchSubscription(url)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch subscription: %w", err)
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("subscription returned no nodes")
	}

	cmd.Printf("Subscription: found %d nodes\n", len(items))
	for i, item := range items {
		marker := "  "
		if allNodes || i == nodeIndex {
			marker = "> "
		}
		cmd.Printf("%s[%d] %s (%s, %s:%d)\n", marker, i, item.Remarks, item.Protocol, item.Address, item.Port)
	}

	if allNodes {
		cmd.Printf("Using all %d nodes with balancer (leastPing)\n", len(items))
		return v2ray.ConvertMultiToXrayJSON(items, host, port)
	}

	if nodeIndex < 0 || nodeIndex >= len(items) {
		return nil, fmt.Errorf("node index %d out of range (0-%d), use --node to select", nodeIndex, len(items)-1)
	}

	selected := items[nodeIndex]
	cmd.Printf("Using node [%d]: %s\n", nodeIndex, selected.Remarks)
	return v2ray.ConvertToXrayJSON(selected, host, port)
}

// configFromEncryptedAPI downloads and decrypts config from an encrypted API.
func configFromEncryptedAPI(cmd *cobra.Command, url string, host string, port int) ([]byte, error) {
	cfg, err := v2ray.FetchEncryptedConfig(url, host, port)
	if err != nil {
		return nil, err
	}
	cmd.Println("Loaded encrypted config from API")
	return cfg, nil
}

// configFromAny tries subscription first, falls back to encrypted API.
func configFromAny(cmd *cobra.Command, url string, host string, port int, nodeIndex int, allNodes bool) ([]byte, error) {
	if v2ray.IsShareURL(url) {
		return configFromShareURL(url, host, port)
	}

	// Try as subscription first
	cfg, err := configFromSubscription(cmd, url, host, port, nodeIndex, allNodes)
	if err == nil {
		return cfg, nil
	}

	// Fall back to encrypted API
	cfg2, err2 := configFromEncryptedAPI(cmd, url, host, port)
	if err2 != nil {
		return nil, fmt.Errorf("not a valid subscription (%v) or encrypted API (%w)", err, err2)
	}
	return cfg2, nil
}

func init() {
	rootCmd.AddCommand(vconfigCmd)
}
