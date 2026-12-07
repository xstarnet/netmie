//go:build ios

package NetmieSDK

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/netbirdio/netbird/client/internal"
	"github.com/netbirdio/netbird/client/internal/v2ray"
	log "github.com/sirupsen/logrus"
)

// StartSubscriptionRefresh 在 Extension 内持续刷新，退出 App 不影响计时。
func (c *Client) StartSubscriptionRefresh() {
	c.connectionMutex.Lock()
	defer c.connectionMutex.Unlock()
	if c.subscriptionCancel != nil || c.currentConnection != internal.ConnectionTypeV2Ray {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	fetch := v2ray.FetchMobileSubscription
	if c.v2rayTunnelFD >= 3 {
		fetch = func(ctx context.Context) (string, error) {
			return v2ray.FetchMobileSubscriptionWithDialer(ctx, c.v2rayEgress.Dial)
		}
	}
	c.subscriptionCancel = cancel
	go func() {
		delay := time.Minute
		for {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			encrypted, err := fetch(ctx)
			if err == nil {
				err = c.applySubscription(ctx, encrypted)
			}
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				log.Warnf("订阅刷新失败，保留原配置，30 秒后重试: %v", err)
				delay = 30 * time.Second
			} else {
				delay = time.Minute
			}
		}
	}()
	log.Debug("订阅自动刷新已启动：正常间隔 60 秒，失败间隔 30 秒")
}

func (c *Client) applySubscription(ctx context.Context, encrypted string) error {
	candidate, err := decryptV2RayConfig(encrypted)
	if err != nil {
		return fmt.Errorf("订阅解密或解析失败")
	}
	c.connectionMutex.Lock()
	defer c.connectionMutex.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	old, err := os.ReadFile(c.v2rayConfigPath)
	if err != nil {
		return err
	}
	oldIdentity, _ := v2ray.MobileSubscriptionIdentity(old)
	newIdentity, err := v2ray.MobileSubscriptionIdentity(candidate)
	if err != nil {
		return err
	}
	if oldIdentity == newIdentity && c.currentConnection == internal.ConnectionTypeV2Ray {
		log.Debug("订阅刷新成功：节点未变化，保持当前连接")
		return nil
	}
	validate := v2ray.ValidateMobileSubscription
	if c.v2rayTunnelFD >= 3 {
		validate = v2ray.ValidateMobileTunnelSubscription
	}
	if err := validate(candidate, c.v2rayProxyAll); err != nil {
		return err
	}
	// 串行更换内核，避免双内核同时占用 Extension 的内存。
	if err := v2ray.ReloadMobileSubscription(old, candidate, c.setV2RayConfigFromJSON, func() error {
		if c.v2rayEngine != nil {
			err := c.v2rayEngine.Stop()
			c.v2rayEngine = nil
			if err != nil {
				return err
			}
		}
		return c.connectV2RayInternal()
	}); err != nil {
		return err
	}
	log.Info("订阅刷新成功：节点配置已更新，内核已重载")
	return nil
}
