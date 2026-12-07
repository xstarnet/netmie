//go:build ios

package NetmieSDK

import (
	"fmt"
	"sync"

	"github.com/netbirdio/netbird/client/internal/v2ray"
	"gopkg.in/natefinch/lumberjack.v2"

	log "github.com/sirupsen/logrus"
)

var (
	sharedLogFile *lumberjack.Logger
	sharedLogMu   sync.Mutex
)

// SetLogTimezoneOffset 接收 iOS 宿主的本机 UTC 偏移（秒）。
func SetLogTimezoneOffset(offsetSeconds int) {
	v2ray.SetMobileLogTimezoneOffset(offsetSeconds)
}

// InitSharedLog 初始化 Go 与 Swift 共用的轮转日志文件。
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

	// 将 Go 日志写入共享文件。
	log.SetOutput(f)
	if previous != nil {
		_ = previous.Close()
	}
	log.SetLevel(log.InfoLevel)

	log.Debug("shared log initialized")
	return nil
}

// AppendLog 记录 Swift 的普通状态日志。
func AppendLog(message string) {
	AppendLogWithLevel("info", message)
}

// AppendLogWithLevel 让 Swift 状态与异常使用同一日志格式。
func AppendLogWithLevel(level, message string) {
	sharedLogMu.Lock()
	defer sharedLogMu.Unlock()
	if sharedLogFile != nil {
		parsedLevel, err := log.ParseLevel(level)
		if err != nil {
			parsedLevel = log.InfoLevel
		}
		log.StandardLogger().Log(parsedLevel, message)
	}
}
