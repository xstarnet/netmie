package v2ray

import (
	"context"
	"fmt"
	"net"
	"os"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"
)

// EngineStatus represents the V2Ray engine status
type EngineStatus int

const (
	StatusStopped EngineStatus = iota
	StatusStarting
	StatusRunning
	StatusStopping
)

func (s EngineStatus) String() string {
	switch s {
	case StatusStopped:
		return "stopped"
	case StatusStarting:
		return "starting"
	case StatusRunning:
		return "running"
	case StatusStopping:
		return "stopping"
	default:
		return "unknown"
	}
}

// EngineMode represents the V2Ray engine mode
type EngineMode int

const (
	// ModeProxy runs V2Ray as a local proxy (SOCKS5/HTTP)
	ModeProxy EngineMode = iota
	// ModeTUN runs V2Ray with TUN interface (system-wide VPN)
	ModeTUN
)

// Engine represents the V2Ray engine
type Engine struct {
	mobileTunnel *MobileTunnel

	mu            sync.RWMutex
	status        EngineStatus
	mode          EngineMode
	configManager *ConfigManager
	tunManager    *TunManager
	routeManager  *RouteManager
	xrayWrapper   *XrayWrapper
	geoDataDir    string // directory for geoip.dat/geosite.dat (empty = default)
	proxyAll      bool   // true = all traffic via proxy (strip geo routing rules)
	mobileRouting bool   // explicit CN-only policy; no automatic geo downloads
	logFilePath   string // if set, xray-core error/access logs go to this file
	ctx           context.Context
	cancel        context.CancelFunc
}

// NewEngine creates a new V2Ray engine in proxy mode
func NewEngine(configPath string) *Engine {
	return &Engine{
		status:        StatusStopped,
		mode:          ModeProxy,
		configManager: NewConfigManager(configPath),
	}
}

// NewEngineWithMode creates a new V2Ray engine with specified mode
func NewEngineWithMode(configPath string, mode EngineMode) *Engine {
	return &Engine{
		status:        StatusStopped,
		mode:          mode,
		configManager: NewConfigManager(configPath),
	}
}

// NewEngineWithGeoDir creates a new V2Ray engine with a custom geo data directory.
// This is useful on iOS where files must be stored in a specific container.
func NewEngineWithGeoDir(configPath string, mode EngineMode, geoDataDir string) *Engine {
	return &Engine{
		status:        StatusStopped,
		mode:          mode,
		configManager: NewConfigManager(configPath),
		geoDataDir:    geoDataDir,
	}
}

// SetProxyAll controls whether all traffic goes through the proxy.
// When true, geo-based routing rules are stripped so all traffic uses the proxy outbound.
// When false (default), geo routing rules are preserved (CN direct, others proxy).
// Must be called before Start().
func (e *Engine) SetProxyAll(proxyAll bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.proxyAll = proxyAll
}

// SetMobileRouting enables the app-owned CN-only routing policy before Start.
func (e *Engine) SetMobileRouting(enabled bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.mobileRouting = enabled
}

// SetLogFilePath sets the file path for xray-core error/access logs.
// Must be called before Start().
func (e *Engine) SetLogFilePath(path string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.logFilePath = path
}

// Start starts the V2Ray engine
func (e *Engine) Start(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.status != StatusStopped {
		return fmt.Errorf("engine is already running or starting")
	}

	e.status = StatusStarting
	log.Debugf("Starting V2Ray engine in %s mode...", e.getModeString())

	// Create context
	e.ctx, e.cancel = context.WithCancel(ctx)

	// Check geo data availability (do NOT download here — no network yet)
	geoManager := NewGeoDataManager(GeoDataConfig{DataDir: e.geoDataDir})
	geoAvailable := geoManager.IsAvailable()
	if e.mobileRouting && !e.proxyAll && (e.geoDataDir == "" || !geoAvailable) {
		e.status = StatusStopped
		e.cancel()
		return fmt.Errorf("smart routing rules are unavailable; reopen the app to prepare them")
	}
	if geoAvailable {
		// Tell xray-core where to find geoip.dat and geosite.dat
		os.Setenv("XRAY_LOCATION_ASSET", geoManager.GetDataDir())
		log.Debug("Geo data available, routing rules will use geoip/geosite")
	} else {
		log.Debug("Geo data not available, will start without geo routing rules")
	}

	// Load configuration
	if err := e.configManager.Load(); err != nil {
		e.status = StatusStopped
		return fmt.Errorf("failed to load config: %w", err)
	}

	// Check if ports are available
	if e.mobileTunnel == nil {
		if err := e.checkPortsAvailable(); err != nil {
			e.status = StatusStopped
			return fmt.Errorf("port check failed: %w", err)
		}
	}

	// Only create TUN and routes in TUN mode
	if e.mode == ModeTUN {
		// Create TUN interface
		e.tunManager = NewTunManager(nil)
		if err := e.tunManager.Create(); err != nil {
			e.status = StatusStopped
			return fmt.Errorf("failed to create TUN interface: %w", err)
		}

		// Initialize route manager
		e.routeManager = NewRouteManager(&RouteConfig{
			TableID:       V2RayRouteTableID,
			InterfaceName: e.tunManager.GetName(),
		})

		// Setup routes
		if err := e.routeManager.Setup(); err != nil {
			_ = e.tunManager.Destroy()
			e.status = StatusStopped
			return fmt.Errorf("failed to setup routes: %w", err)
		}
	}

	rawJSON := e.configManager.GetRawJSON()
	if e.mobileRouting {
		var err error
		if e.mobileTunnel != nil {
			rawJSON, err = BuildMobileTunnelRouting(rawJSON, e.proxyAll)
		} else {
			rawJSON, err = BuildMobileRouting(rawJSON, e.proxyAll)
		}
		if err != nil {
			e.status = StatusStopped
			e.cancel()
			return fmt.Errorf("configure mobile routing: %w", err)
		}
	} else if !geoAvailable || e.proxyAll {
		// Strip geo routing rules if geo data unavailable or user wants all traffic via proxy
		if e.proxyAll {
			log.Info("ProxyAll mode: stripping geo routing rules, all traffic will use proxy")
		}
		stripped, err := StripGeoRoutingRules(rawJSON)
		if err != nil {
			log.Warnf("Failed to strip geo routing rules: %v", err)
		} else {
			rawJSON = stripped
		}
	} else {
		// Geo available + smart routing: ensure geo rules exist (CN direct, ads blocked)
		log.Info("Smart routing: injecting geo rules (CN direct, ads blocked, others via proxy/balancer)")
		injected, err := EnsureGeoRoutingRules(rawJSON)
		if err != nil {
			log.Warnf("Failed to inject geo routing rules: %v", err)
		} else {
			rawJSON = injected
		}
	}

	// Inject xray-core log file path if set
	if e.logFilePath != "" && e.mobileTunnel == nil {
		injected, err := InjectLogPath(rawJSON, e.logFilePath)
		if err != nil {
			log.Warnf("Failed to inject log path: %v", err)
		} else {
			rawJSON = injected
		}
	}

	if e.logFilePath != "" && e.mobileTunnel != nil {
		injected, err := injectMobileLog(rawJSON, e.logFilePath)
		if err != nil {
			log.Warn("无法打开受限的 Xray 日志")
		} else {
			rawJSON = injected
		}
	}

	// Start xray-core with raw JSON (preserves all config fields like realitySettings, grpcSettings, etc.)
	e.xrayWrapper = NewXrayWrapper(rawJSON)
	e.xrayWrapper.mobile = e.mobileTunnel
	if err := e.xrayWrapper.Start(e.ctx); err != nil {
		if e.mode == ModeTUN {
			_ = e.routeManager.Cleanup()
			_ = e.tunManager.Destroy()
		}
		e.status = StatusStopped
		return fmt.Errorf("failed to start xray-core: %w", err)
	}

	e.status = StatusRunning
	log.Debugf("V2Ray engine started successfully in %s mode", e.getModeString())

	// After successful start, download geo data in background via the proxy
	// Skip if proxyAll is set (geo data not needed) or geoDataDir is empty (e.g. iOS)
	if !e.mobileRouting && !e.proxyAll && e.geoDataDir != "" && (!geoAvailable || geoManager.NeedsUpdate()) {
		go e.downloadGeoViaProxy(geoManager)
	}

	return nil
}

func (e *Engine) getModeString() string {
	if e.mode == ModeTUN || e.mobileTunnel != nil {
		return "TUN"
	}
	return "Proxy"
}

// checkPortsAvailable checks if all required ports are available
func (e *Engine) checkPortsAvailable() error {
	config := e.configManager.Get()
	if config == nil {
		return fmt.Errorf("config is nil")
	}

	// Check inbound ports
	for _, inbound := range config.Inbounds {
		if inbound.Port == 0 {
			continue
		}

		// Try to listen on the port
		addr := fmt.Sprintf(":%d", inbound.Port)
		listener, err := net.Listen("tcp", addr)
		if err != nil {
			return fmt.Errorf("port %d is already in use (protocol: %s)", inbound.Port, inbound.Protocol)
		}
		listener.Close()
	}

	return nil
}

// Stop stops the V2Ray engine
func (e *Engine) Stop() error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.status != StatusRunning {
		return nil
	}

	e.status = StatusStopping
	log.Debug("Stopping V2Ray engine...")

	var errs []error

	// Cancel context
	if e.cancel != nil {
		e.cancel()
	}

	// Stop xray-core
	if e.xrayWrapper != nil {
		if err := e.xrayWrapper.Stop(); err != nil {
			log.Warnf("Failed to stop xray-core: %v", err)
			errs = append(errs, fmt.Errorf("xray stop: %w", err))
		}
	}

	// Cleanup routes and TUN only in TUN mode
	if e.mode == ModeTUN {
		if e.routeManager != nil {
			if err := e.routeManager.Cleanup(); err != nil {
				log.Warnf("Failed to cleanup routes: %v", err)
				errs = append(errs, fmt.Errorf("route cleanup: %w", err))
			}
		}

		if e.tunManager != nil {
			if err := e.tunManager.Destroy(); err != nil {
				log.Warnf("Failed to destroy TUN interface: %v", err)
				errs = append(errs, fmt.Errorf("tun destroy: %w", err))
			}
		}
	}

	e.status = StatusStopped
	log.Debug("V2Ray engine stopped")

	if len(errs) > 0 {
		return fmt.Errorf("engine stop errors: %v", errs)
	}
	return nil
}

// GetStatus returns the current engine status
func (e *Engine) GetStatus() EngineStatus {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.status
}

// GetStatusInfo returns detailed status information
func (e *Engine) GetStatusInfo() map[string]interface{} {
	e.mu.RLock()
	defer e.mu.RUnlock()

	info := map[string]interface{}{
		"status": e.status.String(),
	}

	if e.tunManager != nil {
		info["interface"] = e.tunManager.GetName()
		info["ip"] = e.tunManager.GetIP()
	}

	if e.configManager != nil {
		info["config_version"] = e.configManager.GetVersion()
	}

	return info
}

// downloadGeoViaProxy downloads geo data using the running local proxy.
func (e *Engine) downloadGeoViaProxy(geoManager *GeoDataManager) {
	// Wait a moment for the proxy to fully initialize
	select {
	case <-time.After(3 * time.Second):
	case <-e.ctx.Done():
		return
	}

	// Find the HTTP proxy port from config
	proxyAddr := ""
	config := e.configManager.Get()
	if config != nil {
		for _, inbound := range config.Inbounds {
			if inbound.Protocol == "http" || inbound.Protocol == "socks" {
				listen := inbound.Listen
				if listen == "" {
					listen = "127.0.0.1"
				}
				proxyAddr = fmt.Sprintf("http://%s:%d", listen, inbound.Port)
				break
			}
		}
	}
	if proxyAddr == "" {
		proxyAddr = "http://127.0.0.1:10808"
	}

	log.Infof("Downloading geo data via proxy %s ...", proxyAddr)
	if err := geoManager.DownloadViaProxy(proxyAddr); err != nil {
		log.Warnf("Background geo data download failed: %v (will retry next time)", err)
	} else {
		log.Info("Geo data downloaded successfully, will be used on next connection")
	}
}
