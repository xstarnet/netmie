package v2ray

import (
	"bytes"
	"context"
	"fmt"
	"sync"

	log "github.com/sirupsen/logrus"
	"github.com/xtls/xray-core/core"
)

// XrayWrapper wraps v2ray-core functionality
type XrayWrapper struct {
	mu        sync.RWMutex
	rawJSON   []byte // raw JSON config passed directly to xray-core
	instance  *core.Instance
	running   bool
	ctx       context.Context
	cancel    context.CancelFunc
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

	log.Info("Starting v2ray-core...")

	// Debug: print the actual config being sent to v2ray
	log.Debugf("V2Ray config JSON: %s", string(xw.rawJSON))

	// Create v2ray instance from raw JSON config (preserves all fields)
	reader := bytes.NewReader(xw.rawJSON)
	v2rayConfig, err := core.LoadConfig("json", reader)
	if err != nil {
		log.Errorf("core.LoadConfig failed: %v", err)
		return fmt.Errorf("failed to load v2ray config: %w", err)
	}
	log.Info("v2ray config loaded successfully")

	// Create v2ray instance
	instance, err := core.New(v2rayConfig)
	if err != nil {
		log.Errorf("core.New failed: %v", err)
		return fmt.Errorf("failed to create v2ray instance: %w", err)
	}
	log.Info("v2ray instance created successfully")

	// Create context for v2ray
	xw.ctx, xw.cancel = context.WithCancel(ctx)

	// Start v2ray instance
	if err := instance.Start(); err != nil {
		log.Errorf("instance.Start failed: %v", err)
		_ = instance.Close()
		return fmt.Errorf("failed to start v2ray: %w", err)
	}

	xw.instance = instance
	xw.running = true
	log.Info("v2ray-core started successfully")
	return nil
}

// Stop stops v2ray-core
func (xw *XrayWrapper) Stop() error {
	xw.mu.Lock()
	defer xw.mu.Unlock()

	if !xw.running {
		return fmt.Errorf("v2ray is not running")
	}

	log.Info("Stopping v2ray-core...")

	// Cancel context
	if xw.cancel != nil {
		xw.cancel()
	}

	// Close v2ray instance
	if xw.instance != nil {
		if err := xw.instance.Close(); err != nil {
			log.Warnf("Error closing v2ray instance: %v", err)
		}
		xw.instance = nil
	}

	xw.running = false
	log.Info("v2ray-core stopped successfully")
	return nil
}

// IsRunning returns whether v2ray is running
func (xw *XrayWrapper) IsRunning() bool {
	xw.mu.RLock()
	defer xw.mu.RUnlock()
	return xw.running
}
