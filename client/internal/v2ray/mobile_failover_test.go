package v2ray

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/features/routing"
	routingSession "github.com/xtls/xray-core/features/routing/session"
)

// 使用本地代理模拟节点存活、断线和恢复，不访问公网。
func TestMobileAutomaticFailover(t *testing.T) {
	var firstDown, secondDown atomic.Bool
	proxy := func(tag string, down *atomic.Bool, delay time.Duration) map[string]interface{} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, buffer, err := w.(http.Hijacker).Hijack()
			if err != nil {
				return
			}
			defer conn.Close()
			if down.Load() {
				return
			}
			_ = conn.SetDeadline(time.Now().Add(time.Second))
			fmt.Fprint(buffer, "HTTP/1.1 200 Connection established\r\n\r\n")
			_ = buffer.Flush()
			if _, err := http.ReadRequest(buffer.Reader); err != nil {
				return
			}
			time.Sleep(delay)
			fmt.Fprint(buffer, "HTTP/1.1 204 No Content\r\nConnection: close\r\n\r\n")
			_ = buffer.Flush()
		}))
		t.Cleanup(server.Close)
		host, port, err := net.SplitHostPort(server.Listener.Addr().String())
		require.NoError(t, err)
		number, err := strconv.Atoi(port)
		require.NoError(t, err)
		return map[string]interface{}{"tag": tag, "protocol": "http", "settings": map[string]interface{}{"servers": []interface{}{map[string]interface{}{"address": host, "port": number}}}}
	}
	config := map[string]interface{}{"outbounds": []interface{}{proxy("proxy-0", &firstDown, time.Millisecond), proxy("proxy-1", &secondDown, 80*time.Millisecond), map[string]interface{}{"tag": "direct", "protocol": "freedom"}}}
	raw, err := json.Marshal(config)
	require.NoError(t, err)
	raw, err = BuildMobileRouting(raw, true)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &config))
	observation := config["observatory"].(map[string]interface{})
	require.Equal(t, "15s", observation["probeInterval"])
	require.Equal(t, true, observation["enableConcurrency"])
	observation["probeInterval"] = "100ms"
	observation["probeURL"] = "http://probe.test/generate_204"
	raw, err = json.Marshal(config)
	require.NoError(t, err)
	parsed, err := core.LoadConfig("json", bytes.NewReader(raw))
	require.NoError(t, err)
	instance, err := core.New(parsed)
	require.NoError(t, err)
	defer instance.Close()
	router := instance.GetFeature(routing.RouterType()).(routing.Router)
	view := &XrayWrapper{rawJSON: raw, instance: instance, running: true}
	selected := func() string {
		ctx := session.ContextWithOutbounds(context.Background(), []*session.Outbound{{Target: xnet.TCPDestination(xnet.ParseAddress("198.51.100.7"), 443)}})
		route, err := router.PickRoute(routingSession.AsRoutingContext(ctx))
		if err != nil {
			return "error"
		}
		return route.GetOutboundTag()
	}
	// 探测完成前和全部失效时回退到有效代理候选，不回落直连也不落入黑洞。
	require.Equal(t, "proxy-0", selected())
	require.NoError(t, instance.Start())
	waitFor := func(expectedRoute, expectedSelected string) {
		require.Eventually(t, func() bool {
			snapshot, err := view.NodeSnapshot()
			if err != nil {
				return false
			}
			return selected() == expectedRoute && snapshot.SelectedTag == expectedSelected && len(snapshot.Nodes) == 2
		}, 5*time.Second, 25*time.Millisecond, "expected route=%s selected=%s", expectedRoute, expectedSelected)
	}
	waitFor("proxy-0", "proxy-0")
	firstDown.Store(true)
	waitFor("proxy-1", "proxy-1")
	secondDown.Store(true)
	waitFor("proxy-0", "")
	firstDown.Store(false)
	waitFor("proxy-0", "proxy-0")
}
