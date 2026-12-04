package v2ray

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"time"

	"github.com/xtls/xray-core/core"
)

const MobileSubscriptionURL = "https://www.miemie.tech/public/v2ray/outbounds"

// FetchMobileSubscription 绕过系统代理拉取，避免所有节点失效时刷新也被阻断。
func FetchMobileSubscription(ctx context.Context) (string, error) {
	return FetchMobileSubscriptionWithDialer(ctx, nil)
}

func FetchMobileSubscriptionWithDialer(ctx context.Context, dial func(context.Context, string, string) (net.Conn, error)) (string, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if dial != nil {
		transport.DialContext = dial
	}
	transport.Proxy = nil
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 25 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	return fetchMobileSubscription(ctx, client, MobileSubscriptionURL)
}

func fetchMobileSubscription(ctx context.Context, client *http.Client, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Cache-Control", "no-cache, no-store")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", errors.New("subscription request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("subscription HTTP %d", resp.StatusCode)
	}
	const maxBytes = 2 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil || len(data) > maxBytes {
		return "", errors.New("invalid subscription response size")
	}
	var payload struct {
		Encrypted bool   `json:"encrypted"`
		Data      string `json:"data"`
	}
	if json.Unmarshal(data, &payload) != nil || !payload.Encrypted || payload.Data == "" {
		return "", errors.New("invalid encrypted subscription response")
	}
	return payload.Data, nil
}

// MobileSubscriptionIdentity 忽略时间戳、节点顺序和展示标签，保留所有连接参数。
func MobileSubscriptionIdentity(raw []byte) (string, error) {
	var config struct {
		Outbounds []map[string]interface{} `json:"outbounds"`
	}
	if json.Unmarshal(raw, &config) != nil || len(config.Outbounds) == 0 {
		return "", errors.New("invalid subscription outbounds")
	}
	nodes := make([]string, 0, len(config.Outbounds))
	for _, node := range config.Outbounds {
		protocol, _ := node["protocol"].(string)
		if protocol == "freedom" || protocol == "blackhole" || protocol == "dns" {
			continue
		}
		if protocol == "" {
			return "", errors.New("missing outbound protocol")
		}
		delete(node, "tag")
		delete(node, "remarks")
		encoded, err := json.Marshal(node)
		if err != nil {
			return "", err
		}
		nodes = append(nodes, string(encoded))
	}
	if len(nodes) == 0 {
		return "", errors.New("subscription has no proxy nodes")
	}
	sort.Strings(nodes)
	encoded, err := json.Marshal(nodes)
	return string(encoded), err
}

// ValidateMobileSubscription 在关闭当前内核前验证完整的移动端配置。
func ValidateMobileSubscription(raw []byte, proxyAll bool) error {
	if _, err := MobileSubscriptionIdentity(raw); err != nil {
		return err
	}
	built, err := BuildMobileRouting(raw, proxyAll)
	if err != nil {
		return errors.New("invalid mobile routing configuration")
	}
	if _, err := core.LoadConfig("json", bytes.NewReader(built)); err != nil {
		return errors.New("invalid proxy configuration")
	}
	return nil
}

// ReloadMobileSubscription 写入失败不动内核；新配置启动失败则恢复上一次配置。
func ReloadMobileSubscription(old, candidate []byte, persist func([]byte) error, restart func() error) error {
	if err := persist(candidate); err != nil {
		return errors.New("保存新订阅失败，当前内核保持运行")
	}
	if err := restart(); err != nil {
		if err := persist(old); err != nil {
			return errors.New("恢复原订阅文件失败")
		}
		if err := restart(); err != nil {
			return errors.New("新配置和原配置均启动失败，将重试")
		}
		return errors.New("新配置启动失败，已恢复原配置")
	}
	return nil
}
