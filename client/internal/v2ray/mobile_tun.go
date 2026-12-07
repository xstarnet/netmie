package v2ray

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/miekg/dns"
	"github.com/quic-go/quic-go"
	log "github.com/sirupsen/logrus"
	"github.com/xtls/xray-core/common/geodata"
	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/core"
)

const (
	mobileUDPBlock = "xnet-udp-unavailable"
)

var (
	mobileForeignResolvers  = []string{"https://1.1.1.1/dns-query", "https://8.8.8.8/dns-query", "https://1.0.0.1/dns-query"}
	mobileDomesticResolvers = []string{"https://dns.alidns.com/dns-query", "https://doh.pub/dns-query"}
)

type MobileTunnel struct {
	FD             int
	ProxyAll       bool
	PhysicalDial   func(context.Context, string, string) (net.Conn, error)
	PathGeneration func() uint64
	OnFatal        func(error)
}

func (e *Engine) SetMobileTunnel(tunnel *MobileTunnel) {
	e.mobileTunnel = tunnel
	e.mobileRouting = true
	e.proxyAll = tunnel.ProxyAll
}

func BuildMobileTunnelRouting(raw []byte, proxyAll bool) ([]byte, error) {
	built, err := BuildMobileRouting(raw, proxyAll)
	if err != nil {
		return nil, err
	}
	var config map[string]any
	if err := json.Unmarshal(built, &config); err != nil {
		return nil, err
	}
	config["inbounds"] = []any{map[string]any{
		"tag": "xnet-tun", "protocol": "tun", "settings": map[string]any{"name": "utun0", "mtu": 1280},
		"sniffing": map[string]any{"enabled": true, "destOverride": []string{"http", "tls", "quic"}, "routeOnly": true},
	}}
	outbounds := config["outbounds"].([]any)
	for _, value := range outbounds {
		ob := value.(map[string]any)
		tag, _ := ob["tag"].(string)
		// 代理节点的域名交给物理网引导解析，防止代理 DNS 依赖自身。
		if stream, ok := ob["streamSettings"].(map[string]any); ok {
			if sockopt, ok := stream["sockopt"].(map[string]any); ok {
				delete(sockopt, "domainStrategy")
			}
		}
		if tag == "xnet-wire-dns" || tag == mobileUDPBlock {
			return nil, fmt.Errorf("订阅使用保留出站 %s", tag)
		}
	}
	config["outbounds"] = append(outbounds, map[string]any{"tag": "xnet-wire-dns", "protocol": "dns"}, map[string]any{"tag": mobileUDPBlock, "protocol": "blackhole"})
	routing := config["routing"].(map[string]any)
	old := routing["rules"].([]any)
	priority := []any{map[string]any{"type": "field", "inboundTag": []string{"xnet-tun"}, "network": "tcp,udp", "port": "53", "outboundTag": "xnet-wire-dns"}}
	rules := append(priority, old[:len(old)-1]...)
	udpRule := map[string]any{"type": "field", "inboundTag": []string{"xnet-tun"}, "network": "udp", "outboundTag": mobileUDPBlock}
	selectors := mobileUDPCandidates(outbounds)
	if len(selectors) != 0 {
		balancers, _ := routing["balancers"].([]any)
		strategy := "roundRobin"
		if len(balancers) != 0 {
			strategy = "leastPing"
		}
		routing["balancers"] = append(balancers, map[string]any{"tag": "xnet-udp", "selector": selectors, "strategy": map[string]any{"type": strategy}, "fallbackTag": mobileUDPBlock})
		delete(udpRule, "outboundTag")
		udpRule["balancerTag"] = "xnet-udp"
	}
	routing["rules"] = append(rules, udpRule, old[len(old)-1])
	config["log"] = map[string]any{"access": "none", "error": "none", "loglevel": "none"}
	return json.Marshal(config)
}

func ValidateMobileTunnelSubscription(raw []byte, proxyAll bool) error {
	if _, err := MobileSubscriptionIdentity(raw); err != nil {
		return err
	}
	built, err := BuildMobileTunnelRouting(raw, proxyAll)
	if err != nil {
		return err
	}
	_, err = core.LoadConfig("json", bytes.NewReader(built))
	if err != nil {
		return errors.New("移动 TUN 配置无效")
	}
	return nil
}

func mobileUDPCandidates(outbounds []any) []string {
	var tags []string
	for _, value := range outbounds {
		ob := value.(map[string]any)
		tag, _ := ob["tag"].(string)
		if tag == "" || strings.HasPrefix(tag, "xnet-") {
			continue
		}
		switch ob["protocol"] {
		case "shadowsocks":
			tags = append(tags, tag)
		case "vless":
			settings, _ := ob["settings"].(map[string]any)
			if flow, _ := settings["flow"].(string); flow == "xtls-rprx-vision" {
				continue
			}
			peers, _ := settings["vnext"].([]any)
			blocked := false
			for _, peer := range peers {
				server, _ := peer.(map[string]any)
				users, _ := server["users"].([]any)
				for _, user := range users {
					account, _ := user.(map[string]any)
					if account["flow"] == "xtls-rprx-vision" {
						blocked = true
					}
				}
			}
			if !blocked {
				tags = append(tags, tag)
			}
		}
	}
	return tags
}

type mobileRuntime struct {
	ctx               context.Context
	tunnel            *MobileTunnel
	instance          *core.Instance
	domains           geodata.DomainMatcher
	direct, proxy     *http.Transport
	foreignResolvers  []string
	domesticResolvers []string
	mu                sync.RWMutex
	udp               map[string]time.Time
	generation        uint64
	candidates        []string
	cache             map[string]dnsCacheEntry
	probes            sync.WaitGroup
	slots             chan struct{}
}

type dnsCacheEntry struct {
	data    []byte
	created time.Time
	expires time.Time
}

func newMobileRuntime(ctx context.Context, tunnel *MobileTunnel, raw []byte) (*mobileRuntime, error) {
	r := &mobileRuntime{
		ctx:               ctx,
		tunnel:            tunnel,
		foreignResolvers:  mobileForeignResolvers,
		domesticResolvers: mobileDomesticResolvers,
		udp:               make(map[string]time.Time),
		cache:             make(map[string]dnsCacheEntry),
		slots:             make(chan struct{}, 32),
	}
	if !tunnel.ProxyAll {
		rules, err := geodata.ParseDomainRules([]string{"domain:miemie.tech", "geosite:cn"}, geodata.Domain_Substr)
		if err != nil {
			return nil, err
		}
		r.domains, err = geodata.DomainReg.BuildDomainMatcher(rules)
		if err != nil {
			return nil, err
		}
	}
	var cfg struct{ Outbounds []any }
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, err
	}
	r.candidates = mobileUDPCandidates(cfg.Outbounds)
	r.direct = mobileHTTPTransport(tunnel.PhysicalDial)
	r.proxy = mobileHTTPTransport(func(dialCtx context.Context, _ string, address string) (net.Conn, error) {
		dest, err := xnet.ParseDestination("tcp:" + address)
		if err != nil {
			return nil, err
		}
		// 隔离 Xray 会话上下文，仅在建连阶段关联 dialCtx，避免单个 DNS 请求结束误杀连接池复用连接。
		isolated, cancel := context.WithCancel(r.ctx)
		stop := context.AfterFunc(dialCtx, cancel)
		isolated = session.ContextWithInbound(isolated, &session.Inbound{Tag: "xnet-dns"})
		conn, err := core.Dial(isolated, r.instance, dest)
		stop()
		if err != nil {
			cancel()
			return nil, err
		}
		return conn, nil
	})
	return r, nil
}

func mobileHTTPTransport(dial func(context.Context, string, string) (net.Conn, error)) *http.Transport {
	return &http.Transport{DialContext: dial, TLSHandshakeTimeout: 5 * time.Second, IdleConnTimeout: 15 * time.Second,
		MaxIdleConns: 4, MaxIdleConnsPerHost: 2, MaxConnsPerHost: 8}
}

func exchangeDoH(ctx context.Context, transport *http.Transport, url string, payload []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")
	resp, err := transport.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("DoH 返回错误")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 65536))
	if err == nil && len(data) > 65535 {
		err = errors.New("DNS 响应超出协议上限")
	}
	return data, err
}

func (r *mobileRuntime) resolve(parent context.Context, wire []byte, udp bool) ([]byte, error) {
	var query dns.Msg
	if err := query.Unpack(wire); err != nil || len(query.Question) != 1 || query.Response || query.Opcode != dns.OpcodeQuery {
		reply := new(dns.Msg)
		reply.SetRcodeFormatError(&query)
		return reply.Pack()
	}
	ctx, cancel := context.WithTimeout(parent, 6*time.Second)
	stop := context.AfterFunc(r.ctx, cancel)
	defer func() { stop(); cancel() }()
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	case <-ctx.Done():
		mobileLogWarn("dns-slots", "移动端 DNS 并发槽位繁忙导致请求取消: %v", ctx.Err())
		return r.dnsFailure(&query)
	}
	q := query.Question[0]
	direct := r.domains != nil && r.domains.MatchAny(strings.TrimSuffix(strings.ToLower(q.Name), "."))
	transport, resolvers, routeKind := r.proxy, r.foreignResolvers, "proxy"
	if direct {
		transport, resolvers, routeKind = r.direct, r.domesticResolvers, "direct"
	}
	// 除事务 ID 外保留查询内容，包含 EDNS 标志和选项。
	key := routeKind + ":" + string(wire[2:])
	now := time.Now()
	r.mu.RLock()
	entry := r.cache[key]
	r.mu.RUnlock()
	var result dns.Msg
	if now.Before(entry.expires) && result.Unpack(entry.data) == nil {
		elapsed := uint32(now.Sub(entry.created) / time.Second)
		for _, section := range [][]dns.RR{result.Answer, result.Ns, result.Extra} {
			for _, record := range section {
				if record.Header().Rrtype != dns.TypeOPT {
					record.Header().Ttl -= min(record.Header().Ttl, elapsed)
				}
			}
		}
	} else {
		var data []byte
		var lastErr error
		resolved := false
		for idx, resolverURL := range resolvers {
			attemptTimeout := 3 * time.Second
			if idx == len(resolvers)-1 {
				attemptTimeout = 4 * time.Second
			}
			attemptCtx, attemptCancel := context.WithTimeout(ctx, attemptTimeout)
			respData, err := exchangeDoH(attemptCtx, transport, resolverURL, wire)
			attemptCancel()
			if err != nil {
				lastErr = err
				mobileLogWarn("doh-fail-"+resolverURL, "DoH 上游失败(%s/%s): %v", routeKind, resolverURL, err)
				if ctx.Err() != nil {
					break
				}
				continue
			}
			var candidate dns.Msg
			if unpackErr := candidate.Unpack(respData); unpackErr != nil || !candidate.Response || len(candidate.Question) != 1 ||
				!strings.EqualFold(q.Name, candidate.Question[0].Name) || q.Qtype != candidate.Question[0].Qtype || q.Qclass != candidate.Question[0].Qclass {
				lastErr = errors.New("DoH 返回了不匹配的 DNS 响应")
				mobileLogWarn("doh-bad-"+resolverURL, "DoH 上游返回无效报文(%s/%s)", routeKind, resolverURL)
				continue
			}
			// 若上游返回 SERVFAIL 且还有备用上游，优先尝试备用上游。
			if candidate.Rcode == dns.RcodeServerFailure && idx+1 < len(resolvers) {
				lastErr = errors.New("DoH 上游返回 SERVFAIL")
				mobileLogWarn("doh-servfail-"+resolverURL, "DoH 上游返回 SERVFAIL，尝试备用(%s/%s)", routeKind, resolverURL)
				continue
			}
			data = respData
			result = candidate
			resolved = true
			break
		}
		if !resolved {
			mobileLogWarn("doh-all-failed-"+routeKind, "所有 %s DoH 上游均失败，返回 SERVFAIL: %v", routeKind, lastErr)
			return r.dnsFailure(&query)
		}
		if result.Rcode == dns.RcodeSuccess && !result.Truncated && len(result.Answer) > 0 && len(data) <= 4096 {
			ttl := uint32(300)
			for _, section := range [][]dns.RR{result.Answer, result.Ns, result.Extra} {
				for _, record := range section {
					if record.Header().Rrtype != dns.TypeOPT {
						ttl = min(ttl, record.Header().Ttl)
					}
				}
			}
			r.mu.Lock()
			if len(r.cache) >= 128 {
				clear(r.cache)
			}
			if ttl > 0 {
				r.cache[key] = dnsCacheEntry{data, now, now.Add(time.Duration(ttl) * time.Second)}
			}
			r.mu.Unlock()
		}
	}
	result.Id = query.Id
	if udp {
		limit := 512
		if opt := query.IsEdns0(); opt != nil {
			limit = max(512, min(1232, int(opt.UDPSize())))
		}
		result.Truncate(limit)
	}
	return result.Pack()
}

func (r *mobileRuntime) dnsFailure(query *dns.Msg) ([]byte, error) {
	result := new(dns.Msg)
	result.SetRcode(query, dns.RcodeServerFailure)
	return result.Pack()
}

func (r *mobileRuntime) udpAvailable(tag string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.tunnel.PathGeneration() == r.generation && time.Now().Before(r.udp[tag])
}

func (r *mobileRuntime) start() {
	r.probes.Go(func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		var generation uint64
		var next time.Time
		for r.ctx.Err() == nil {
			current := r.tunnel.PathGeneration()
			if current != generation || time.Now().After(next) {
				if current != generation {
					r.direct.CloseIdleConnections()
					r.proxy.CloseIdleConnections()
				}
				generation = current
				r.mu.Lock()
				if r.generation != current {
					clear(r.udp)
					clear(r.cache)
				}
				r.generation = current
				r.mu.Unlock()
				for _, tag := range r.candidates {
					if r.ctx.Err() != nil || current != r.tunnel.PathGeneration() {
						break
					}
					ok := r.probeUDP(tag)
					r.mu.Lock()
					_, wasAvailable := r.udp[tag]
					if ok {
						r.udp[tag] = time.Now().Add(2 * time.Minute)
					} else {
						delete(r.udp, tag)
					}
					r.mu.Unlock()
					if ok != wasAvailable {
						log.Infof("UDP/QUIC 节点探测状态变化: %s -> available=%v", tag, ok)
					}
				}
				next = time.Now().Add(45 * time.Second)
			}
			select {
			case <-r.ctx.Done():
				return
			case <-tick.C:
			}
		}
	})
}

func (r *mobileRuntime) close() {
	r.probes.Wait()
	r.direct.CloseIdleConnections()
	r.proxy.CloseIdleConnections()
}

func (r *mobileRuntime) probeUDP(tag string) bool {
	ctx, cancel := context.WithTimeout(r.ctx, 4*time.Second)
	defer cancel()
	remote := &net.UDPAddr{IP: net.ParseIP("1.1.1.1"), Port: 443}
	conn, err := core.Dial(session.SetForcedOutboundTagToContext(ctx, tag), r.instance, xnet.UDPDestination(xnet.IPAddress(remote.IP), 443))
	if err != nil {
		return false
	}
	var closeOnce sync.Once
	closeConn := func() { closeOnce.Do(func() { _ = conn.Close() }) }
	stop := context.AfterFunc(ctx, closeConn)
	transport := &quic.Transport{Conn: connectedPacketConn{Conn: conn, remote: remote}}
	defer func() { stop(); closeConn(); _ = transport.Close() }()
	q, err := transport.Dial(ctx, remote, &tls.Config{ServerName: "cloudflare-dns.com", NextProtos: []string{"h3"}}, &quic.Config{HandshakeIdleTimeout: 3 * time.Second})
	if err != nil {
		return false
	}
	_ = q.CloseWithError(0, "")
	return true
}

type connectedPacketConn struct {
	net.Conn
	remote net.Addr
}

func (c connectedPacketConn) ReadFrom(p []byte) (int, net.Addr, error) {
	n, err := c.Read(p)
	return n, c.remote, err
}
func (c connectedPacketConn) WriteTo(p []byte, _ net.Addr) (int, error) { return c.Write(p) }
