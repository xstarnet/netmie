package v2ray

import (
	"bytes"
	"context"
	"fmt"
	"sync"

	log "github.com/sirupsen/logrus"
	"github.com/xtls/xray-core/app/router"
	"github.com/xtls/xray-core/core"
	dnsout "github.com/xtls/xray-core/proxy/dns"
	"github.com/xtls/xray-core/proxy/tun"
)

// XrayWrapper wraps v2ray-core functionality
type XrayWrapper struct {
	mobile      *MobileTunnel
	startMobile func()
	stopMobile  func()
	mu          sync.RWMutex
	rawJSON     []byte // raw JSON config passed directly to xray-core
	instance    *core.Instance
	running     bool
	ctx         context.Context
	cancel      context.CancelFunc
}

// NewXrayWrapper creates a new v2ray wrapper from raw JSON config bytes
func NewXrayWrapper(rawJSON []byte) *XrayWrapper {
	return &XrayWrapper{
		rawJSON: rawJSON,
		running: false,
	}
}

// Start starts v2ray-core
func (xw *XrayWrapper) Start(ctx context.Context) error {
	xw.mu.Lock()
	defer xw.mu.Unlock()

	if xw.running {
		return fmt.Errorf("v2ray is already running")
	}

	log.Debug("Starting v2ray-core...")

	// 配置包含节点凭据，仅记录大小。
	log.Debugf("V2Ray config size: %d bytes", len(xw.rawJSON))

	// Create v2ray instance from raw JSON config (preserves all fields)
	reader := bytes.NewReader(xw.rawJSON)
	v2rayConfig, err := core.LoadConfig("json", reader)
	if err != nil {
		log.Errorf("core.LoadConfig failed: %v", err)
		return fmt.Errorf("failed to load v2ray config: %w", err)
	}
	log.Debug("v2ray config loaded successfully")

	// Create v2ray instance
	xw.ctx, xw.cancel = context.WithCancel(ctx)
	var instance *core.Instance
	var stop func()
	if xw.mobile != nil {
		runtime, setupErr := newMobileRuntime(xw.ctx, xw.mobile, xw.rawJSON)
		if setupErr != nil {
			xw.cancel()
			return setupErr
		}
		stop = runtime.close
		scope := tun.WithMobileFD(xw.ctx, xw.mobile.FD)
		if xw.mobile.OnFatal != nil {
			scope = tun.WithMobileFatalHandler(scope, xw.mobile.OnFatal)
		}
		scope = dnsout.WithWireResolver(scope, runtime.resolve)
		scope = router.WithMobileUDPFilter(scope, runtime.udpAvailable)
		instance, err = core.NewWithContext(scope, v2rayConfig)
		if err == nil {
			runtime.instance = instance
			xw.startMobile = runtime.start
		}
	} else {
		instance, err = core.New(v2rayConfig)
	}
	xw.stopMobile = stop
	if err != nil {
		xw.cancel()
		if stop != nil {
			stop()
		}
		log.Errorf("core.New failed: %v", err)
		return fmt.Errorf("failed to create v2ray instance: %w", err)
	}
	log.Debug("v2ray instance created successfully")

	// Start v2ray instance
	if err := instance.Start(); err != nil {
		log.Errorf("instance.Start failed: %v", err)
		xw.cancel()
		if stop != nil {
			stop()
		}
		_ = instance.Close()
		return fmt.Errorf("failed to start v2ray: %w", err)
	}

	xw.instance = instance
	if xw.startMobile != nil {
		xw.startMobile()
	}
	xw.running = true
	log.Debug("v2ray-core started successfully")
	return nil
}

// Stop stops v2ray-core
func (xw *XrayWrapper) Stop() error {
	xw.mu.Lock()
	defer xw.mu.Unlock()

	if !xw.running {
		return fmt.Errorf("v2ray is not running")
	}

	log.Debug("Stopping v2ray-core...")

	// Cancel context
	if xw.cancel != nil {
		xw.cancel()
	}

	if xw.stopMobile != nil {
		xw.stopMobile()
	}
	var closeErr error
	if xw.instance != nil {
		closeErr = xw.instance.Close()
		xw.instance = nil
	}

	xw.running = false
	return closeErr
}

// IsRunning returns whether v2ray is running
func (xw *XrayWrapper) IsRunning() bool {
	xw.mu.RLock()
	defer xw.mu.RUnlock()
	return xw.running
}
