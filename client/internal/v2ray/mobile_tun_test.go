package v2ray

import (
	"context"
	"time"

	"encoding/json"
	"github.com/miekg/dns"
	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/session"
	dnsout "github.com/xtls/xray-core/proxy/dns"
	"strings"
	"testing"

	"github.com/xtls/xray-core/core"
)

func TestMobileTunnelRouting(t *testing.T) {
	raw := []byte(`{"outbounds":[{"tag":"proxy-0","protocol":"shadowsocks","settings":{"servers":[{"address":"192.0.2.1","port":443,"method":"aes-256-gcm","password":"fixture"}]}},{"tag":"direct","protocol":"freedom"}]}`)
	for _, proxyAll := range []bool{false, true} {
		t.Run(map[bool]string{false: "smart", true: "global"}[proxyAll], func(t *testing.T) {
			data, err := BuildMobileTunnelRouting(raw, proxyAll)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := core.LoadConfig("json", strings.NewReader(strings.NewReplacer("geosite:cn", "domain:cn.test", "geoip:cn", "203.0.113.0/24", "geoip:private", "10.0.0.0/8").Replace(string(data)))); err != nil {
				t.Fatal(err)
			}
			var config struct {
				Inbounds []struct{ Protocol string }
				Routing  struct {
					Rules []struct{ Port, OutboundTag, BalancerTag string }
				}
			}
			if err := json.Unmarshal(data, &config); err != nil {
				t.Fatal(err)
			}
			if len(config.Inbounds) != 1 || config.Inbounds[0].Protocol != "tun" {
				t.Fatal("两种模式都应只启用 TUN")
			}
			rules := config.Routing.Rules
			if rules[0].Port != "53" || rules[0].OutboundTag != "xnet-wire-dns" {
				t.Fatal("系统 DNS 必须先于普通选路")
			}
			if rules[len(rules)-2].BalancerTag != "xnet-udp" {
				t.Fatal("代理 UDP 需要通过能力探测")
			}
		})
	}
}

func TestMobileWireDNSCarriesHTTPSQuestion(t *testing.T) {
	config, err := core.LoadConfig("json", strings.NewReader(`{
	 "outbounds":[{"tag":"xnet-wire-dns","protocol":"dns"}],
	 "routing":{"rules":[{"type":"field","inboundTag":["xnet-tun"],"port":"53","outboundTag":"xnet-wire-dns"}]}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	scope := dnsout.WithWireResolver(ctx, func(_ context.Context, raw []byte, _ bool) ([]byte, error) {
		var query dns.Msg
		if err := query.Unpack(raw); err != nil {
			return nil, err
		}
		return new(dns.Msg).SetReply(&query).Pack()
	})
	instance, err := core.NewWithContext(scope, config)
	if err != nil {
		t.Fatal(err)
	}
	defer instance.Close()
	if err := instance.Start(); err != nil {
		t.Fatal(err)
	}
	target, err := xnet.ParseDestination("tcp:198.18.0.2:53")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := core.Dial(session.ContextWithInbound(ctx, &session.Inbound{Tag: "xnet-tun"}), instance, target)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	query := new(dns.Msg).SetQuestion("gemini.google.com.", dns.TypeHTTPS)
	dnsConn := &dns.Conn{Conn: conn}
	if err := dnsConn.WriteMsg(query); err != nil {
		t.Fatal(err)
	}
	reply, err := dnsConn.ReadMsg()
	if err != nil {
		t.Fatal(err)
	}
	if reply == nil || !reply.Response || reply.Id != query.Id || len(reply.Question) != 1 || reply.Question[0].Qtype != dns.TypeHTTPS {
		t.Fatalf("原始 HTTPS 查询没有交给实例内解析器：%v", reply)
	}
}
