//go:build ios

package NetmieSDK

import (
	"fmt"
	"github.com/netbirdio/netbird/client/internal/v2ray"
	"gopkg.in/natefinch/lumberjack.v2"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"
)

var (
	sharedLogFile *lumberjack.Logger
	sharedLogMu   sync.Mutex
)

// InitSharedLog sets up a shared log file for both Go and Swift logs.
// Logrus output goes to this file. Swift calls AppendLog() to write here too.
func InitSharedLog(filePath string) error {
	sharedLogMu.Lock()
	defer sharedLogMu.Unlock()

	if sharedLogFile != nil && sharedLogFile.Filename == filePath {
		return nil
	}
	if err := v2ray.TrimMobileLog(filePath); err != nil {
		return fmt.Errorf("准备共享日志：%w", err)
	}
	f := &lumberjack.Logger{Filename: filePath, MaxSize: 2, MaxBackups: 1, MaxAge: 7}

	previous := sharedLogFile
	sharedLogFile = f

	// Direct logrus to the shared file
	log.SetOutput(f)
	if previous != nil {
		_ = previous.Close()
	}
	log.SetLevel(log.InfoLevel)

	log.Info("shared log initialized")
	return nil
}

// AppendLog writes a line to the shared log file (called from Swift via gomobile).
func AppendLog(message string) {
	sharedLogMu.Lock()
	defer sharedLogMu.Unlock()
	if sharedLogFile != nil {
		ts := time.Now().Format("15:04:05.000")
		fmt.Fprintf(sharedLogFile, "%s [swift] %s\n", ts, message)
	}
}
