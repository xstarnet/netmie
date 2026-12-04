//go:build ios

package NetmieSDK

import (
	"runtime/debug"
	"sync"
	"time"
)

var v2rayMemoryOnce sync.Once

// The Go soft limit leaves room for Swift and native allocations in the
// Network Extension. It must be set before parsing rules, not after startup.
func initV2RayMemory() {
	v2rayMemoryOnce.Do(func() {
		debug.SetGCPercent(10)
		debug.SetMemoryLimit(30 * 1024 * 1024)
		go func() {
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			for range ticker.C {
				debug.FreeOSMemory()
			}
		}()
	})
}
