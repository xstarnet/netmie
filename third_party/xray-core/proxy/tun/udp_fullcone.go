package tun

import (
	"io"
	"sync"
	"time"

	"github.com/xtls/xray-core/common/buf"
	"github.com/xtls/xray-core/common/net"
)

type packet struct {
	data []byte
	dest *net.Destination
}

type udpFlowKey struct{ source, target net.Destination }

type udpConnectionHandler struct {
	sync.Mutex
	workers          sync.WaitGroup
	udpConns         map[udpFlowKey]*udpConn
	closed           bool
	mobile           bool
	handleConnection func(net.Conn, net.Destination)
	writePacket      func([]byte, net.Destination, net.Destination) error
}

func newUdpConnectionHandler(handleConnection func(net.Conn, net.Destination), writePacket func([]byte, net.Destination, net.Destination) error, mobile bool) *udpConnectionHandler {
	return &udpConnectionHandler{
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
		if u.mobile {
			if len(u.udpConns) >= 128 {
				return
			}
			queue = 32
		}
		conn = &udpConn{handler: u, key: key, egress: make(chan *packet, queue), done: make(chan struct{}), src: src, dst: dst}
		u.udpConns[key] = conn
		u.workers.Go(func() { u.handleConnection(conn, dst) })
	}
	select {
	case conn.egress <- &packet{data: data, dest: &dst}:
	default:
	}
}

func (u *udpConnectionHandler) connectionFinished(conn *udpConn) {
	u.Lock()
	defer u.Unlock()
	if u.udpConns[conn.key] == conn {
		delete(u.udpConns, conn.key)
		close(conn.done)
	}
}

func (u *udpConnectionHandler) Close() {
	u.Lock()
	u.closed = true
	for _, conn := range u.udpConns {
		close(conn.done)
	}
	clear(u.udpConns)
	u.Unlock()
	u.workers.Wait()
}

// udp connection abstraction
type udpConn struct {
	handler *udpConnectionHandler

	key    udpFlowKey
	done   chan struct{}
	egress chan *packet
	src    net.Destination
	dst    net.Destination
}

func (c *udpConn) nextPacket() (*packet, error) {
	select {
	case <-c.done:
		return nil, io.EOF
	default:
	}
	select {
	case <-c.done:
		return nil, io.EOF
	case p := <-c.egress:
		return p, nil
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
		b.Release()
	}
	return nil
}

// Write returning packets back
func (c *udpConn) Write(p []byte) (int, error) {
	// sending packets back mean sending payload with source/destination reversed
	err := c.handler.writePacket(p, c.dst, c.src)
	if err != nil {
		return 0, nil
	}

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
	return nil
}

func (c *udpConn) SetReadDeadline(t time.Time) error {
	return nil
}

func (c *udpConn) SetWriteDeadline(t time.Time) error {
	return nil
}
