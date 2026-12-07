package tun

import (
	"context"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/xtls/xray-core/common/buf"
	"github.com/xtls/xray-core/common/errors"
	"github.com/xtls/xray-core/common/net"
)

const (
	mobileMaxUDPConns     = 256
	mobileUDPQueueSize    = 16
	mobileDNSUDPIdle      = 10 * time.Second
	mobileDefaultUDPIdle  = 60 * time.Second
	udpEvictLogInterval   = 15 * time.Second
)

type packet struct {
	data []byte
	dest *net.Destination
}

type udpFlowKey struct{ source, target net.Destination }

type udpConnectionHandler struct {
	sync.Mutex
	ctx              context.Context
	workers          sync.WaitGroup
	udpConns         map[udpFlowKey]*udpConn
	closed           bool
	mobile           bool
	handleConnection func(net.Conn, net.Destination)
	writePacket      func([]byte, net.Destination, net.Destination) error
	lastEvictLog     time.Time
	evictedSinceLog  int
}

func newUdpConnectionHandler(ctx context.Context, handleConnection func(net.Conn, net.Destination), writePacket func([]byte, net.Destination, net.Destination) error, mobile bool) *udpConnectionHandler {
	return &udpConnectionHandler{
		ctx:              ctx,
		udpConns:         make(map[udpFlowKey]*udpConn),
		handleConnection: handleConnection,
		writePacket:      writePacket,
		mobile:           mobile,
	}
}

func (u *udpConnectionHandler) HandlePacket(src, dst net.Destination, data []byte) {
	key := udpFlowKey{source: src}
	if u.mobile {
		// 每个目标独立选路，避免同一 App 的多路 QUIC 共用第一个目的地的出站。
		key.target = dst
	}
	u.Lock()
	defer u.Unlock()
	if u.closed {
		return
	}
	conn := u.udpConns[key]
	if conn == nil {
		queue := 1024
		var idle time.Duration
		if u.mobile {
			if len(u.udpConns) >= mobileMaxUDPConns {
				u.evictOldestLocked()
			}
			queue = mobileUDPQueueSize
			idle = mobileDefaultUDPIdle
			if dst.Port == 53 {
				idle = mobileDNSUDPIdle
			}
		}
		conn = &udpConn{
			handler:     u,
			key:         key,
			egress:      make(chan *packet, queue),
			done:        make(chan struct{}),
			wakeup:      make(chan struct{}, 1),
			src:         src,
			dst:         dst,
			idleTimeout: idle,
		}
		conn.touch()
		u.udpConns[key] = conn
		u.workers.Go(func() { u.handleConnection(conn, dst) })
	} else {
		conn.touch()
	}
	select {
	case conn.egress <- &packet{data: data, dest: &dst}:
	default:
	}
}

// evictOldestLocked 在移动端达到 UDP 会话上限时按 LRU 淘汰最久未活跃会话，避免新 DNS/UDP 请求被静默丢弃。
func (u *udpConnectionHandler) evictOldestLocked() {
	var oldest *udpConn
	var oldestAt int64
	for _, candidate := range u.udpConns {
		activeAt := candidate.lastActive.Load()
		if oldest == nil || activeAt < oldestAt {
			oldest = candidate
			oldestAt = activeAt
		}
	}
	if oldest == nil {
		return
	}
	delete(u.udpConns, oldest.key)
	oldest.closeDone()
	u.evictedSinceLog++
	now := time.Now()
	if u.lastEvictLog.IsZero() || now.Sub(u.lastEvictLog) >= udpEvictLogInterval {
		errors.LogWarning(u.ctx, "移动端 TUN UDP 会话触及上限(", mobileMaxUDPConns, ")，已按 LRU 淘汰 ", u.evictedSinceLog, " 个最久未活跃会话")
		u.lastEvictLog = now
		u.evictedSinceLog = 0
	}
}

func (u *udpConnectionHandler) connectionFinished(conn *udpConn) {
	u.Lock()
	defer u.Unlock()
	if u.udpConns[conn.key] == conn {
		delete(u.udpConns, conn.key)
	}
	conn.closeDone()
}

func (u *udpConnectionHandler) Close() {
	u.Lock()
	u.closed = true
	for _, conn := range u.udpConns {
		conn.closeDone()
	}
	clear(u.udpConns)
	u.Unlock()
	u.workers.Wait()
}

// udp connection abstraction
type udpConn struct {
	handler *udpConnectionHandler

	key          udpFlowKey
	done         chan struct{}
	closeOnce    sync.Once
	wakeup       chan struct{}
	egress       chan *packet
	src          net.Destination
	dst          net.Destination
	idleTimeout  time.Duration
	lastActive   atomic.Int64
	deadlineMu   sync.Mutex
	readDeadline time.Time
}

func (c *udpConn) touch() {
	c.lastActive.Store(time.Now().UnixNano())
}

func (c *udpConn) closeDone() {
	c.closeOnce.Do(func() {
		close(c.done)
	})
}

func (c *udpConn) effectiveWaitDuration() (time.Duration, bool) {
	c.deadlineMu.Lock()
	deadline := c.readDeadline
	c.deadlineMu.Unlock()

	var wait time.Duration
	var hasLimit bool
	if c.idleTimeout > 0 {
		wait = c.idleTimeout
		hasLimit = true
	}
	if !deadline.IsZero() {
		remaining := time.Until(deadline)
		if !hasLimit || remaining < wait {
			wait = remaining
			hasLimit = true
		}
	}
	return wait, hasLimit
}

func (c *udpConn) nextPacket() (*packet, error) {
	for {
		select {
		case <-c.done:
			return nil, io.EOF
		default:
		}
		select {
		case p := <-c.egress:
			c.touch()
			return p, nil
		default:
		}

		wait, hasLimit := c.effectiveWaitDuration()
		if hasLimit && wait <= 0 {
			return nil, io.EOF
		}

		if !hasLimit {
			select {
			case <-c.done:
				return nil, io.EOF
			case p := <-c.egress:
				c.touch()
				return p, nil
			case <-c.wakeup:
				continue
			}
		}

		timer := time.NewTimer(wait)
		select {
		case <-c.done:
			timer.Stop()
			return nil, io.EOF
		case p := <-c.egress:
			timer.Stop()
			c.touch()
			return p, nil
		case <-c.wakeup:
			timer.Stop()
			continue
		case <-timer.C:
			return nil, io.EOF
		}
	}
}

func (c *udpConn) ReadMultiBuffer() (buf.MultiBuffer, error) {
	for {
		e, err := c.nextPacket()
		if err != nil {
			return nil, err
		}

		b := buf.NewWithSize(int32(len(e.data)))
		if _, err := b.Write(e.data); err != nil {
			b.Release()
			continue
		}
		b.UDP = e.dest

		return buf.MultiBuffer{b}, nil
	}
}

// Read packets from the connection
func (c *udpConn) Read(p []byte) (int, error) {
	e, err := c.nextPacket()
	if err != nil {
		return 0, err
	}
	n := copy(p, e.data)
	if n != len(e.data) {
		return 0, io.ErrShortBuffer
	}
	return n, nil
}

func (c *udpConn) WriteMultiBuffer(mb buf.MultiBuffer) error {
	for i, b := range mb {
		dst := c.dst
		if b.UDP != nil && !c.handler.mobile {
			if b.UDP.Address.Family().IsDomain() {
				// 域名形式的回包继续使用原始 IP 目标。
			} else {
				dst = *b.UDP
			}
		}
		err := c.handler.writePacket(b.Bytes(), dst, c.src)
		if err != nil {
			buf.ReleaseMulti(mb[i:])
			return err
		}
		c.touch()
		b.Release()
	}
	return nil
}

// Write returning packets back
func (c *udpConn) Write(p []byte) (int, error) {
	// sending packets back mean sending payload with source/destination reversed
	err := c.handler.writePacket(p, c.dst, c.src)
	if err != nil {
		return 0, err
	}
	c.touch()
	return len(p), nil
}

func (c *udpConn) Close() error {
	c.handler.connectionFinished(c)

	return nil
}

func (c *udpConn) LocalAddr() net.Addr {
	return c.dst.RawNetAddr()
}

func (c *udpConn) RemoteAddr() net.Addr {
	return c.src.RawNetAddr()
}

func (c *udpConn) SetDeadline(t time.Time) error {
	return c.SetReadDeadline(t)
}

func (c *udpConn) SetReadDeadline(t time.Time) error {
	c.deadlineMu.Lock()
	c.readDeadline = t
	c.deadlineMu.Unlock()
	select {
	case c.wakeup <- struct{}{}:
	default:
	}
	return nil
}

func (c *udpConn) SetWriteDeadline(t time.Time) error {
	return nil
}
