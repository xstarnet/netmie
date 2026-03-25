package v2ray

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/netbirdio/netbird/util/crypt"
)

// FetchEncryptedConfig downloads, decrypts, and merges an encrypted config from a URL.
// Returns a complete xray-core JSON config with inbounds set to the given host:port.
func FetchEncryptedConfig(url, host string, port int) ([]byte, error) {
	encryptedData, err := DownloadEncryptedConfig(url)
	if err != nil {
		return nil, fmt.Errorf("failed to download config: %w", err)
	}

	plaintext, err := DecryptConfig(encryptedData)
	if err != nil {
		return nil, fmt.Errorf("failed to decrypt config: %w", err)
	}

	fullConfig, err := MergeInbounds(plaintext, host, port)
	if err != nil {
		return nil, fmt.Errorf("failed to merge inbounds: %w", err)
	}

	return fullConfig, nil
}

// DownloadEncryptedConfig downloads encrypted config from an HTTP endpoint.
// Expects response format: {"data": "base64-encrypted-data", "encrypted": true}
func DownloadEncryptedConfig(url string) ([]byte, error) {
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

	var response struct {
		Data      string `json:"data"`
		Encrypted bool   `json:"encrypted"`
		Error     string `json:"error"`
	}

	if err := json.Unmarshal(data, &response); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	if response.Error != "" {
		return nil, fmt.Errorf("server error: %s", response.Error)
	}

	if !response.Encrypted {
		return nil, fmt.Errorf("server returned unencrypted data")
	}

	return []byte(response.Data), nil
}

// DecryptConfig decrypts AES-256-GCM encrypted config with the embedded key.
func DecryptConfig(encryptedData []byte) ([]byte, error) {
	cipher, err := crypt.NewFieldEncrypt(crypt.GetEmbeddedKey())
	if err != nil {
		return nil, fmt.Errorf("failed to initialize cipher: %w", err)
	}

	decrypted, err := cipher.Decrypt(string(encryptedData))
	if err != nil {
		return nil, fmt.Errorf("decryption failed: %w", err)
	}

	return []byte(decrypted), nil
}

// MergeInbounds merges server-provided outbounds with client-generated inbounds.
func MergeInbounds(serverConfig []byte, host string, port int) ([]byte, error) {
	fixed, err := FixConfigJSON(serverConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to fix config: %w", err)
	}

	var config map[string]interface{}
	if err := json.Unmarshal(fixed, &config); err != nil {
		return nil, fmt.Errorf("invalid server config JSON: %w", err)
	}

	config["inbounds"] = []map[string]interface{}{
		{
			"listen":   host,
			"port":     port,
			"protocol": "http",
			"tag":      "http-in",
		},
	}

	fullConfig, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("failed to marshal config: %w", err)
	}

	return fullConfig, nil
}
