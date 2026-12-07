//go:build ios

package v2ray

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/miekg/dns"
	log "github.com/sirupsen/logrus"
	"github.com/xtls/xray-core/transport/internet"
	"golang.org/x/sys/unix"
)

type mobilePath struct {
	index      int
	ipv4, ipv6 bool
	nat64      netip.Prefix
}

type MobileEgress struct {
	mu                 sync.RWMutex
	path               mobilePath
	generation         atomic.Uint64
	bootstrapTransport *http.Transport
	dnsCache           map[string]bootstrapEntry
}

type bootstrapEntry struct {
	ips        []net.IP
	expires    time.Time
	generation uint64
}

func NewMobileEgress() *MobileEgress {
	e := &MobileEgress{dnsCache: make(map[string]bootstrapEntry)}
	e.bootstrapTransport = mobileHTTPTransport(func(ctx context.Context, _ string, address string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		return e.dialIPs(ctx, e.bootstrapAddresses(host), "443", nil)
	})
	return e
}

func (e *MobileEgress) Install() {
	internet.SetPhysicalSocketPolicy(&internet.PhysicalSocketPolicy{
		Dial: e.dial, ListenPacket: e.listenPacket, ResolveUDP: e.resolveUDP,
	})
}

func (e *MobileEgress) Update(name string, ipv4, ipv6 bool, prefix string) {
	index := 0
	if name != "" {
		if iface, err := net.InterfaceByName(name); err == nil && iface.Flags&net.FlagLoopback == 0 && !strings.HasPrefix(iface.Name, "utun") {
			// 蜂窝接口可能带有点对点标志。
			index = iface.Index
		}
	}
	e.mu.Lock()
	nat64, _ := netip.ParsePrefix(prefix)
	path := mobilePath{index, ipv4, ipv6, nat64}
	changed := e.path != path
	if changed {
		e.path = path
		e.generation.Add(1)
		clear(e.dnsCache)
		e.bootstrapTransport.CloseIdleConnections()
	}
	e.mu.Unlock()
	if changed {
		log.Debugf("物理出站路径更新: iface=%q index=%d ipv4=%v ipv6=%v nat64=%q", name, index, ipv4, ipv6, prefix)
	}
}

func (e *MobileEgress) Generation() uint64 { return e.generation.Load() }
func (e *MobileEgress) snapshot() mobilePath {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.path
}

func (e *MobileEgress) Dial(ctx context.Context, network, address string) (net.Conn, error) {
	return e.dial(ctx, network, address, nil)
}

func (e *MobileEgress) dial(ctx context.Context, _ string, address string, previous func(string, string, syscall.RawConn) error) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	ips, err := e.lookup(ctx, host)
	if err != nil {
		return nil, err
	}
	return e.dialIPs(ctx, ips, port, previous)
}

// bootstrapAddresses 使用固定的加密解析入口，同时保留 HTTP 的证书域名校验。
func (e *MobileEgress) bootstrapAddresses(host string) []netip.Addr {
	state := e.snapshot()
	var values []string
	switch host {
	case "dns.alidns.com":
		if state.ipv4 || state.nat64.IsValid() {
			values = append(values, "223.5.5.5", "223.6.6.6")
		}
		if state.ipv6 {
			values = append(values, "2400:3200::1", "2400:3200:baba::1")
		}
	case "doh.pub":
		if state.ipv4 || state.nat64.IsValid() {
			values = append(values, "1.12.12.12", "120.53.53.53")
		}
	case "cloudflare-dns.com":
		if state.ipv4 || state.nat64.IsValid() {
			values = append(values, "1.1.1.1", "1.0.0.1")
		}
		if state.ipv6 {
			values = append(values, "2606:4700:4700::1111", "2606:4700:4700::1001")
		}
	case "dns.google":
		if state.ipv4 || state.nat64.IsValid() {
			values = append(values, "8.8.8.8", "8.8.4.4")
		}
		if state.ipv6 {
			values = append(values, "2001:4860:4860::8888", "2001:4860:4860::8844")
		}
	}
	addrs := make([]netip.Addr, 0, len(values))
	for _, value := range values {
		addrs = append(addrs, netip.MustParseAddr(value))
	}
	return addrs
}

func (p mobilePath) reachableAddress(ip netip.Addr) netip.Addr {
	if !ip.Is4() || ip.IsLoopback() || p.ipv4 || !p.ipv6 || !p.nat64.IsValid() {
		return ip
	}
	bytes := p.nat64.Addr().As16()
	v4 := ip.As4()
	copy(bytes[12:], v4[:])
	return netip.AddrFrom16(bytes)
}

func (e *MobileEgress) dialIPs(ctx context.Context, ips []netip.Addr, port string, previous func(string, string, syscall.RawConn) error) (net.Conn, error) {
	var last error
	for _, ip := range ips {
		ip = e.snapshot().reachableAddress(ip)
		network := "tcp4"
		if ip.Is6() {
			network = "tcp6"
		}
		dialer := net.Dialer{Timeout: 3 * time.Second, Control: e.control(ip, previous)}
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		last = err
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	if last == nil {
		last = errors.New("物理接口没有可用地址")
	}
	return nil, last
}

func (e *MobileEgress) control(target netip.Addr, previous func(string, string, syscall.RawConn) error) func(string, string, syscall.RawConn) error {
	return func(network, address string, raw syscall.RawConn) error {
		if previous != nil {
			if err := previous(network, address, raw); err != nil {
				return err
			}
		}
		if target.IsLoopback() {
			return nil
		}
		state := e.snapshot()
		if state.index == 0 || (target.Is4() && !state.ipv4) || (target.Is6() && !state.ipv6) {
			mobileLogWarn("egress-unavailable", "物理出站不可用: target=%s index=%d ipv4=%v ipv6=%v", target, state.index, state.ipv4, state.ipv6)
			return errors.New("没有可用的物理出站接口")
		}
		var bindErr error
		err := raw.Control(func(fd uintptr) {
			if target.Is6() {
				bindErr = unix.SetsockoptInt(int(fd), unix.IPPROTO_IPV6, unix.IPV6_BOUND_IF, state.index)
			} else {
				bindErr = unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_BOUND_IF, state.index)
			}
		})
		joined := errors.Join(err, bindErr)
		if joined != nil {
			mobileLogWarn("egress-bind-fail", "绑定物理接口失败(index=%d target=%s): %v", state.index, target, joined)
		}
		return joined
	}
}

func (e *MobileEgress) listenPacket(ctx context.Context, target string, local *net.UDPAddr, previous func(string, string, syscall.RawConn) error) (net.PacketConn, error) {
	remote, err := netip.ParseAddrPort(target)
	if err != nil {
		return nil, err
	}
	ip := remote.Addr().Unmap()
	network := "udp4"
	if ip.Is6() {
		network = "udp6"
	}
	lc := net.ListenConfig{Control: e.control(ip, previous)}
	return lc.ListenPacket(ctx, network, local.String())
}
func (e *MobileEgress) resolveUDP(ctx context.Context, address string) (*net.UDPAddr, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	ips, err := e.lookup(ctx, host)
	if err != nil {
		return nil, err
	}
	return net.ResolveUDPAddr("udp", net.JoinHostPort(e.snapshot().reachableAddress(ips[0]).String(), port))
}

func (e *MobileEgress) lookup(ctx context.Context, host string) ([]netip.Addr, error) {
	if host == "localhost" {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{ip.Unmap()}, nil
	}
	state := e.snapshot()
	if addresses := e.bootstrapAddresses(host); len(addresses) != 0 {
		return addresses, nil
	}
	generation := e.Generation()
	if state.index == 0 {
		return nil, errors.New("物理接口尚未就绪")
	}
	e.mu.RLock()
	entry := e.dnsCache[host]
	e.mu.RUnlock()
	if entry.generation == generation && time.Now().Before(entry.expires) {
		var out []netip.Addr
		for _, ip := range entry.ips {
			if a, ok := netip.AddrFromSlice(ip); ok {
				out = append(out, a.Unmap())
			}
		}
		if len(out) > 0 {
			return out, nil
		}
	}
	// 只有代理节点、加密 DNS 上游及订阅控制面需要物理网引导解析。
	type answer struct{ ips []netip.Addr }
	replies := make(chan answer, 2)
	types := []uint16{}
	if state.ipv6 {
		types = append(types, dns.TypeAAAA)
	}
	if state.ipv4 || state.nat64.IsValid() {
		types = append(types, dns.TypeA)
	}
	for _, qtype := range types {
		go func() {
			var result answer
			defer func() { replies <- result }()
			query := new(dns.Msg)
			query.SetQuestion(dns.Fqdn(host), qtype)
			data, err := query.Pack()
			if err != nil {
				return
			}
			var response []byte
			for _, bootstrapURL := range []string{
				"https://dns.alidns.com/dns-query",
				"https://doh.pub/dns-query",
				"https://cloudflare-dns.com/dns-query",
			} {
				attempt, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
				response, err = exchangeDoH(attempt, e.bootstrapTransport, bootstrapURL, data)
				cancel()
				if err == nil {
					break
				}
				if ctx.Err() != nil {
					break
				}
			}
			data = response
			if err != nil {
				mobileLogWarn("bootstrap-dns-fail", "物理网加密引导解析失败(%s): %v", host, err)
				return
			}
			var msg dns.Msg
			if msg.Unpack(data) != nil || msg.Id != query.Id || !msg.Response || len(msg.Question) != 1 || msg.Question[0].Qtype != qtype || !strings.EqualFold(msg.Question[0].Name, query.Question[0].Name) {
				return
			}
			for _, rr := range msg.Answer {
				switch record := rr.(type) {
				case *dns.A:
					if a, ok := netip.AddrFromSlice(record.A); ok {
						result.ips = append(result.ips, a.Unmap())
					}
				case *dns.AAAA:
					if a, ok := netip.AddrFromSlice(record.AAAA); ok {
						result.ips = append(result.ips, a)
					}
				}
			}
		}()
	}
	var ips []netip.Addr
	for range types {
		select {
		case answer := <-replies:
			ips = append(ips, answer.ips...)
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if len(ips) == 0 {
		return nil, errors.New("物理网加密引导解析失败")
	}
	if e.Generation() != generation {
		return nil, errors.New("引导解析期间物理网络已切换")
	}
	entry = bootstrapEntry{generation: generation, expires: time.Now().Add(20 * time.Second)}
	for _, ip := range ips {
		entry.ips = append(entry.ips, ip.AsSlice())
	}
	e.mu.Lock()
	if len(e.dnsCache) >= 64 {
		clear(e.dnsCache)
	}
	e.dnsCache[host] = entry
	e.mu.Unlock()
	return ips, nil
}
