package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"

	"github.com/spf13/cobra"

	"github.com/netbirdio/netbird/client/internal/v2ray"
	"github.com/netbirdio/netbird/client/proto"
	"github.com/netbirdio/netbird/util/crypt"
)

var (
	vconfigHost string
	vconfigPort int
	vconfigNode int // which node to use from subscription (0-based index)
)

var vconfigCmd = &cobra.Command{
	Use:   "vconfig <input>",
	Short: "Update V2Ray configuration",
	Long: `Update V2Ray configuration from various input formats:

  Share URL:        netmie vconfig "vless://uuid@server:443?security=reality&..."
  Subscription URL: netmie vconfig "https://subscribe.example.com/sub"
  Encrypted API:    netmie vconfig "https://api.example.com/v2ray/config"

Supported share URL schemes: vless://, vmess://, trojan://, ss://
Subscription URLs return base64-encoded lists of share URLs.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		cmd.SetOut(cmd.OutOrStdout())
		input := args[0]

		var fullConfig []byte
		var err error

		switch {
		case v2ray.IsShareURL(input):
			// Direct share URL (vless://, vmess://, trojan://, ss://)
			fullConfig, err = configFromShareURL(input, vconfigHost, vconfigPort)
			if err != nil {
				return fmt.Errorf("failed to parse share URL: %w", err)
			}
			cmd.Println("✓ Parsed share URL successfully")

		case v2ray.IsSubscriptionURL(input):
			// Could be subscription URL or encrypted config API
			fullConfig, err = configFromSubscriptionOrAPI(cmd, input, vconfigHost, vconfigPort)
			if err != nil {
				return err
			}

		default:
			return fmt.Errorf("unsupported input format. Use a share URL (vless://, vmess://, trojan://, ss://), subscription URL (https://...), or encrypted config URL")
		}

		// Write config to temp file and send to daemon
		return applyConfig(cmd, fullConfig)
	},
}

// configFromShareURL converts a share URL to xray-core JSON config.
func configFromShareURL(shareURL string, host string, port int) ([]byte, error) {
	profile, err := v2ray.ParseShareURL(shareURL)
	if err != nil {
		return nil, err
	}
	return v2ray.ConvertToXrayJSON(profile, host, port)
}

// configFromSubscriptionOrAPI tries subscription first, falls back to encrypted API.
func configFromSubscriptionOrAPI(cmd *cobra.Command, url string, host string, port int) ([]byte, error) {
	// Try as subscription URL first
	items, subErr := v2ray.FetchSubscription(url)
	if subErr == nil && len(items) > 0 {
		// Subscription parsed successfully
		cmd.Printf("✓ Subscription: found %d nodes\n", len(items))
		for i, item := range items {
			marker := "  "
			if i == vconfigNode {
				marker = "→ "
			}
			cmd.Printf("%s[%d] %s (%s, %s:%d)\n", marker, i, item.Remarks, item.Protocol, item.Address, item.Port)
		}

		if vconfigNode < 0 || vconfigNode >= len(items) {
			return nil, fmt.Errorf("node index %d out of range (0-%d), use --node to select", vconfigNode, len(items)-1)
		}

		selected := items[vconfigNode]
		cmd.Printf("✓ Using node [%d]: %s\n", vconfigNode, selected.Remarks)
		return v2ray.ConvertToXrayJSON(selected, host, port)
	}

	// Fall back to encrypted config API
	encryptedData, err := downloadConfig(url)
	if err != nil {
		// If both failed, report both errors
		if subErr != nil {
			return nil, fmt.Errorf("not a valid subscription (%v) or encrypted API (%w)", subErr, err)
		}
		return nil, fmt.Errorf("failed to download config: %w", err)
	}

	plaintext, err := decryptConfig(encryptedData)
	if err != nil {
		return nil, fmt.Errorf("failed to decrypt config: %w", err)
	}

	fullConfig, err := mergeInbounds(plaintext, host, port)
	if err != nil {
		return nil, fmt.Errorf("failed to merge inbounds: %w", err)
	}

	cmd.Println("✓ Loaded encrypted config from API")
	return fullConfig, nil
}

// applyConfig writes config to temp file and sends to daemon via gRPC.
func applyConfig(cmd *cobra.Command, configJSON []byte) error {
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

	// Connect to daemon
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
	})
	if err != nil {
		return fmt.Errorf("failed to update config: %w", err)
	}

	if !resp.Success {
		return fmt.Errorf("%s", resp.Message)
	}

	cmd.Println("✓ V2Ray configuration updated successfully")
	return nil
}

// downloadConfig downloads encrypted config from HTTP endpoint
func downloadConfig(url string) ([]byte, error) {
	resp, err := http.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, resp.Status)
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	// Parse JSON response
	var response struct {
		Data struct {
			Data      string `json:"data"`
			Encrypted bool   `json:"encrypted"`
		} `json:"data"`
		Code int `json:"code"`
	}

	if err := json.Unmarshal(data, &response); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	if response.Code != 20000 {
		return nil, fmt.Errorf("server returned error code: %d", response.Code)
	}

	if !response.Data.Encrypted {
		return nil, fmt.Errorf("server returned unencrypted data")
	}

	return []byte(response.Data.Data), nil
}

// decryptConfig decrypts AES-256-GCM encrypted config with embedded key
func decryptConfig(encryptedData []byte) ([]byte, error) {
	cipher, err := crypt.NewFieldEncrypt(crypt.GetEmbeddedKey())
	if err != nil {
		return nil, fmt.Errorf("failed to initialize cipher: %w", err)
	}

	encryptedB64 := string(encryptedData)
	decrypted, err := cipher.Decrypt(encryptedB64)
	if err != nil {
		return nil, fmt.Errorf("decryption failed: %w", err)
	}

	return []byte(decrypted), nil
}

// mergeInbounds merges server-provided outbounds with client-generated inbounds
func mergeInbounds(serverConfig []byte, host string, port int) ([]byte, error) {
	// Fix common type issues (port as string, etc.)
	fixed, err := v2ray.FixConfigJSON(serverConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to fix config: %w", err)
	}

	var config map[string]interface{}
	if err := json.Unmarshal(fixed, &config); err != nil {
		return nil, fmt.Errorf("invalid server config JSON: %w", err)
	}

	// Add inbounds configuration
	config["inbounds"] = []map[string]interface{}{
		{
			"listen":   host,
			"port":     port,
			"protocol": "http",
			"tag":      "http-in",
		},
	}

	// Marshal back to JSON
	fullConfig, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("failed to marshal config: %w", err)
	}

	return fullConfig, nil
}

func init() {
	rootCmd.AddCommand(vconfigCmd)
	vconfigCmd.Flags().StringVar(&vconfigHost, "host", "127.0.0.1", "Inbound listen host")
	vconfigCmd.Flags().IntVar(&vconfigPort, "port", 10808, "Inbound HTTP proxy port")
	vconfigCmd.Flags().IntVar(&vconfigNode, "node", 0, "Node index to use from subscription (0-based)")
}
