package v2ray

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/xtls/xray-core/common/geodata"
	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/features/routing"
	routingSession "github.com/xtls/xray-core/features/routing/session"
	"google.golang.org/protobuf/proto"
)

const mobileTestConfig = `{"outbounds":[{"tag":"proxy","protocol":"socks","settings":{"servers":[{"address":"127.0.0.1","port":9}]}},{"tag":"direct","protocol":"freedom"}],"routing":{"rules":[{"type":"field","domain":["geosite:category-ads-all"],"outboundTag":"block"},{"type":"field","network":"tcp,udp","outboundTag":"direct"}]},"dns":{"servers":[{"address":"localhost","domains":["geosite:category-ads-all"]}]}}`

func TestMobileRoutingDecisions(t *testing.T) {
	directory := t.TempDir()
	t.Setenv("XRAY_LOCATION_ASSET", directory)
	// Xray caches matchers by asset name, so isolate fixtures from other engine tests.
	prefix := filepath.Base(filepath.Dir(directory)) + "-"
	write := func(name string, message proto.Message) {
		data, err := proto.Marshal(message)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(directory, prefix+name), data, 0600))
	}
	write("geosite.dat", &geodata.GeoSiteList{Entry: []*geodata.GeoSite{{Code: "CN", Domain: []*geodata.Domain{{Type: geodata.Domain_Domain, Value: "cn.test"}}}}})
	write("geoip.dat", &geodata.GeoIPList{Entry: []*geodata.GeoIP{
		{Code: "CN", Cidr: []*geodata.CIDR{{Ip: []byte{203, 0, 113, 0}, Prefix: 24}}},
		{Code: "PRIVATE", Cidr: []*geodata.CIDR{{Ip: []byte{10, 0, 0, 0}, Prefix: 8}}},
	}})
	for _, proxyAll := range []bool{false, true} {
		name := "smart"
		if proxyAll {
			name = "proxy-all"
		}
		t.Run(name, func(t *testing.T) {
			raw, err := BuildMobileRouting([]byte(mobileTestConfig), proxyAll)
			require.NoError(t, err)
			require.NotContains(t, string(raw), "category-ads-all")
			raw = []byte(strings.NewReplacer("geosite:cn", "ext:"+prefix+"geosite.dat:cn", "geoip:cn", "ext:"+prefix+"geoip.dat:cn", "geoip:private", "ext:"+prefix+"geoip.dat:private").Replace(string(raw)))
			var config map[string]interface{}
			require.NoError(t, json.Unmarshal(raw, &config))
			// Static DNS hosts exercise domain-to-IP routing without external traffic.
			config["dns"].(map[string]interface{})["hosts"] = map[string]string{
				"unlisted.test": "203.0.113.7", "foreign.test": "198.51.100.7",
				"miemie.tech": "198.51.100.7", "www.miemie.tech": "198.51.100.7",
				"deep.api.miemie.tech": "198.51.100.7",
				"notmiemie.tech":       "198.51.100.7", "miemie.tech.example.test": "198.51.100.7",
			}
			raw, err = json.Marshal(config)
			require.NoError(t, err)
			parsed, err := core.LoadConfig("json", bytes.NewReader(raw))
			require.NoError(t, err)
			instance, err := core.New(parsed)
			require.NoError(t, err)
			defer instance.Close()
			router := instance.GetFeature(routing.RouterType()).(routing.Router)
			for _, test := range []struct{ host, tag string }{
				{"www.cn.test", "xnet-direct"}, {"203.0.113.7", "xnet-direct"},
				{"10.0.0.1", "xnet-direct"}, {"unlisted.test", "xnet-direct"},
				{"foreign.test", "proxy"}, {"198.51.100.7", "proxy"},
				{"miemie.tech", "xnet-direct"}, {"www.miemie.tech", "xnet-direct"},
				{"deep.api.miemie.tech", "xnet-direct"},
				{"notmiemie.tech", "proxy"}, {"miemie.tech.example.test", "proxy"},
			} {
				ctx := session.ContextWithOutbounds(context.Background(), []*session.Outbound{{Target: xnet.TCPDestination(xnet.ParseAddress(test.host), 443)}})
				route, err := router.PickRoute(routingSession.AsRoutingContext(ctx))
				require.NoError(t, err, test.host)
				expected := test.tag
				if proxyAll {
					expected = "proxy"
				}
				require.Equal(t, expected, route.GetOutboundTag(), test.host)
			}
		})
	}
}

func TestMobileProxyAllStartsWithoutGeoFiles(t *testing.T) {
	t.Setenv("XRAY_LOCATION_ASSET", t.TempDir())
	raw, err := BuildMobileRouting([]byte(mobileTestConfig), true)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "geoip:")
	require.NotContains(t, string(raw), "geosite:")
	parsed, err := core.LoadConfig("json", bytes.NewReader(raw))
	require.NoError(t, err)
	instance, err := core.New(parsed)
	require.NoError(t, err)
	require.NoError(t, instance.Close())
}

func TestMobileRoutingKeepsSubscriptionBalancer(t *testing.T) {
	raw, err := FixConfigJSON([]byte(`{"outbounds":[{"tag":"proxy","protocol":"socks","settings":{"servers":[{"address":"127.0.0.1","port":9}]}},{"tag":"proxy","protocol":"socks","settings":{"servers":[{"address":"127.0.0.1","port":10}]}}]}`))
	require.NoError(t, err)
	raw, err = BuildMobileRouting(raw, false)
	require.NoError(t, err)
	var config map[string]interface{}
	require.NoError(t, json.Unmarshal(raw, &config))
	routing := config["routing"].(map[string]interface{})
	rules := routing["rules"].([]interface{})
	require.NotEmpty(t, rules[len(rules)-1].(map[string]interface{})["balancerTag"])
	require.NotEmpty(t, routing["balancers"])
}

func TestMobileRoutingRejectsMissingProxy(t *testing.T) {
	_, err := BuildMobileRouting([]byte(`{"outbounds":[{"tag":"direct","protocol":"freedom"}]}`), false)
	require.ErrorContains(t, err, "no proxy outbound")
}
