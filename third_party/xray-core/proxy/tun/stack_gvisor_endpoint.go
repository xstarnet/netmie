package tun

import (
	"context"
	"errors"
	"sync"
	"syscall"
	"time"

	xerrors "github.com/xtls/xray-core/common/errors"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
)

var ErrQueueEmpty = errors.New("queue is empty")

type GVisorDevice interface {
	WritePacket(packet *stack.PacketBuffer) tcpip.Error
	ReadPacket() (byte, *stack.PacketBuffer, error)
	Wait()
}

// LinkEndpoint implements GVisor stack.LinkEndpoint
var _ stack.LinkEndpoint = (*LinkEndpoint)(nil)

type LinkEndpoint struct {
	deviceMTU        uint32
	device           GVisorDevice
	ctx              context.Context
	onFatal          func(error)
	dispatcherCancel context.CancelFunc
	attachMu         sync.Mutex
	done             chan struct{}
}

func (e *LinkEndpoint) MTU() uint32 {
	return e.deviceMTU
}

func (e *LinkEndpoint) SetMTU(_ uint32) {
	// not Implemented, as it is not expected GVisor will be asking tun device to be modified
}

func (e *LinkEndpoint) MaxHeaderLength() uint16 {
	return 0
}

func (e *LinkEndpoint) LinkAddress() tcpip.LinkAddress {
	return ""
}

func (e *LinkEndpoint) SetLinkAddress(_ tcpip.LinkAddress) {
	// not Implemented, as it is not expected GVisor will be asking tun device to be modified
}

func (e *LinkEndpoint) Capabilities() stack.LinkEndpointCapabilities {
	return stack.CapabilityRXChecksumOffload
}

func (e *LinkEndpoint) Attach(dispatcher stack.NetworkDispatcher) {
	e.attachMu.Lock()
	defer e.attachMu.Unlock()
	if dispatcher == nil {
		if e.dispatcherCancel != nil {
			e.dispatcherCancel()
			e.dispatcherCancel = nil
		}
		return
	}
	if e.done != nil {
		select {
		case <-e.done:
		default:
			return
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	e.done, e.dispatcherCancel = done, cancel
	go func() {
		defer close(done)
		e.dispatchLoop(ctx, dispatcher)
	}()
}

func (e *LinkEndpoint) IsAttached() bool {
	e.attachMu.Lock()
	defer e.attachMu.Unlock()
	if e.dispatcherCancel == nil {
		return false
	}
	select {
	case <-e.done:
		return false
	default:
		return true
	}
}

func (e *LinkEndpoint) Wait() {
	e.attachMu.Lock()
	done := e.done
	e.attachMu.Unlock()
	if done != nil {
		<-done
	}
}

func (e *LinkEndpoint) ARPHardwareType() header.ARPHardwareType {
	return header.ARPHardwareNone
}

func (e *LinkEndpoint) AddHeader(buffer *stack.PacketBuffer) {
	// tun interface doesn't have link layer header, it will be added by the OS
}

func (e *LinkEndpoint) ParseHeader(ptr *stack.PacketBuffer) bool {
	return true
}

func (e *LinkEndpoint) Close() { e.Attach(nil) }

func (e *LinkEndpoint) SetOnCloseAction(_ func()) {
}

func (e *LinkEndpoint) WritePackets(packetBufferList stack.PacketBufferList) (int, tcpip.Error) {
	var n int
	var err tcpip.Error

	for _, packetBuffer := range packetBufferList.AsSlice() {
		err = e.device.WritePacket(packetBuffer)
		if err != nil {
			return n, &tcpip.ErrAborted{}
		}
		n++
	}

	return n, nil
}

func isTransientTunReadError(err error) bool {
	return errors.Is(err, syscall.ENOBUFS) || errors.Is(err, syscall.ENOMEM)
}

func (e *LinkEndpoint) dispatchLoop(ctx context.Context, dispatcher stack.NetworkDispatcher) {
	var networkProtocolNumber tcpip.NetworkProtocolNumber
	var version byte
	var packet *stack.PacketBuffer
	var err error
	var lastTransientLog time.Time
	var transientCount int

	logCtx := e.ctx
	if logCtx == nil {
		logCtx = context.Background()
	}

	for {
		select {
		case <-ctx.Done():
			return
		default:
			version, packet, err = e.device.ReadPacket()
			// on "queue empty", ask device to yield slightly and continue
			if errors.Is(err, ErrQueueEmpty) {
				e.device.Wait()
				continue
			}
			// 瞬态缓冲不足错误不应杀死读包线程，短暂退避后继续读取。
			if isTransientTunReadError(err) {
				transientCount++
				now := time.Now()
				if lastTransientLog.IsZero() || now.Sub(lastTransientLog) >= 15*time.Second {
					xerrors.LogWarningInner(logCtx, err, "TUN 读包遇到瞬态错误，已忽略并重试次数=", transientCount)
					lastTransientLog = now
					transientCount = 0
				}
				time.Sleep(10 * time.Millisecond)
				continue
			}
			// 非主动取消时的不可恢复读取错误，记录诊断日志并通知上层触发恢复。
			if err != nil {
				if ctx.Err() == nil {
					xerrors.LogErrorInner(logCtx, err, "TUN 读包线程异常退出")
					if e.onFatal != nil {
						go e.onFatal(err)
					}
				}
				return
			}

			// extract network protocol number from the packet first byte
			// (which is returned separately, since it is so incredibly hard to extract one byte from
			// stack.PacketBuffer without additional memory allocation and full copying it back and forth)
			switch version {
			case 4:
				networkProtocolNumber = header.IPv4ProtocolNumber
			case 6:
				networkProtocolNumber = header.IPv6ProtocolNumber
			default:
				// discard unknown network protocol packet
				packet.DecRef()
				continue
			}

			// dispatch the buffer to the stack
			dispatcher.DeliverNetworkPacket(networkProtocolNumber, packet)
			// signal the buffer that it can be released
			packet.DecRef()
		}
	}
}
