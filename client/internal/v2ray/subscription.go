package v2ray

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// FetchSubscription downloads and parses a subscription URL.
// Subscription URLs return base64-encoded content containing newline-separated share URLs.
// Returns a list of parsed ProfileItems.
func FetchSubscription(subscriptionURL string) ([]*ProfileItem, error) {
	client := &http.Client{
		Timeout: 30 * time.Second,
	}

	req, err := http.NewRequest("GET", subscriptionURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	// Some subscription services check User-Agent
	req.Header.Set("User-Agent", "v2rayN/6.0")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch subscription: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("subscription returned HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	return ParseSubscriptionContent(string(body))
}

// ParseSubscriptionContent parses subscription content (base64 or plain text).
// The content can be:
// 1. Base64-encoded string containing newline-separated share URLs
// 2. Plain text with newline-separated share URLs
func ParseSubscriptionContent(content string) ([]*ProfileItem, error) {
	content = strings.TrimSpace(content)
	if content == "" {
		return nil, fmt.Errorf("empty subscription content")
	}

	// Try base64 decode first
	decoded, err := decodeBase64Flexible(content)
	if err == nil && looksLikeShareURLs(decoded) {
		return ParseMultipleShareURLs(decoded)
	}

	// Try as plain text share URLs
	if looksLikeShareURLs(content) {
		return ParseMultipleShareURLs(content)
	}

	return nil, fmt.Errorf("subscription content is not valid base64 or share URL list")
}

// IsSubscriptionURL checks if the input looks like a subscription HTTP(S) URL
// (as opposed to a share URL like vless://).
func IsSubscriptionURL(input string) bool {
	lower := strings.ToLower(strings.TrimSpace(input))
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

// IsShareURL checks if the input looks like a proxy share URL.
func IsShareURL(input string) bool {
	lower := strings.ToLower(strings.TrimSpace(input))
	return strings.HasPrefix(lower, "vless://") ||
		strings.HasPrefix(lower, "vmess://") ||
		strings.HasPrefix(lower, "trojan://") ||
		strings.HasPrefix(lower, "ss://")
}

// looksLikeShareURLs checks if content contains recognizable share URL schemes.
func looksLikeShareURLs(content string) bool {
	lines := strings.Split(content, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if IsShareURL(line) {
			return true
		}
	}
	return false
}

