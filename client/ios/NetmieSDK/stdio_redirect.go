//go:build ios

package NetmieSDK

import (
	"fmt"
	"os"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"
)

var (
	sharedLogFile *os.File
	sharedLogMu   sync.Mutex
)

// InitSharedLog sets up a shared log file for both Go and Swift logs.
// Logrus output goes to this file. Swift calls AppendLog() to write here too.
func InitSharedLog(filePath string) error {
	sharedLogMu.Lock()
	defer sharedLogMu.Unlock()

	f, err := os.OpenFile(filePath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return fmt.Errorf("open log file: %w", err)
	}
	sharedLogFile = f

	// Direct logrus to the shared file
	log.SetOutput(f)
	log.SetLevel(log.DebugLevel)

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
