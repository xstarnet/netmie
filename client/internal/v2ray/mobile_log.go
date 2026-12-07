package v2ray

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	log "github.com/sirupsen/logrus"
	xapp "github.com/xtls/xray-core/app/log"
	xlog "github.com/xtls/xray-core/common/log"
	"gopkg.in/natefinch/lumberjack.v2"
)

const (
	mobileLogTail         = 256 << 10
	mobileLogRateInterval = 15 * time.Second
)

type rateLogState struct {
	lastAt  time.Time
	skipped int
}

var (
	mobileRateLogMu    sync.Mutex
	mobileRateLogTable = make(map[string]*rateLogState)
)

// mobileLogWarn 按 key 限频记录移动端关键故障日志，避免频繁错误刷爆 2MB 轮转文件。
func mobileLogWarn(key, format string, args ...any) {
	mobileRateLogMu.Lock()
	state := mobileRateLogTable[key]
	if state == nil {
		if len(mobileRateLogTable) >= 64 {
			clear(mobileRateLogTable)
		}
		state = &rateLogState{}
		mobileRateLogTable[key] = state
	}
	now := time.Now()
	if !state.lastAt.IsZero() && now.Sub(state.lastAt) < mobileLogRateInterval {
		state.skipped++
		mobileRateLogMu.Unlock()
		return
	}
	skipped := state.skipped
	state.lastAt = now
	state.skipped = 0
	mobileRateLogMu.Unlock()

	if skipped > 0 {
		log.Warnf(format+"（此前 15s 内已折叠 %d 条同类日志）", append(args, skipped)...)
		return
	}
	log.Warnf(format, args...)
}

// TrimMobileLog 将旧版无上限日志收敛到一段尾部，读取内存固定。
func TrimMobileLog(path string) error {
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.Size() <= 2<<20 {
		return err
	}
	tail := make([]byte, mobileLogTail)
	n, err := file.ReadAt(tail, info.Size()-mobileLogTail)
	if err != nil && err != io.EOF {
		return err
	}
	if _, err = file.WriteAt(tail[:n], 0); err != nil {
		return err
	}
	return file.Truncate(int64(n))
}

// mobileLogLocation 由宿主设置，供共享日志与 Xray 日志并发读取。
var mobileLogLocation atomic.Pointer[time.Location]

// SetMobileLogTimezoneOffset 设置设备当前的 UTC 偏移（秒）。
func SetMobileLogTimezoneOffset(offsetSeconds int) {
	mobileLogLocation.Store(time.FixedZone("", offsetSeconds))
}

func formatMobileLog(at time.Time, level, message string) []byte {
	if location := mobileLogLocation.Load(); location != nil {
		at = at.In(location)
	}
	prefix := at.Format("2006-01-02 15:04:05") + " [" + level + "] "
	var result strings.Builder
	for _, line := range strings.Split(message, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		result.WriteString(prefix)
		result.WriteString(line)
		result.WriteByte('\n')
	}
	return []byte(result.String())
}

// MobileLogFormatter 统一移动端 Go 与 Swift 的日志格式，并保留结构化字段。
type MobileLogFormatter struct{}

func (MobileLogFormatter) Format(entry *log.Entry) ([]byte, error) {
	message := entry.Message
	keys := make([]string, 0, len(entry.Data))
	for key := range entry.Data {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		message += fmt.Sprintf(" %s=%v", key, entry.Data[key])
	}
	level := strings.ToUpper(entry.Level.String())
	if entry.Level == log.WarnLevel {
		level = "WARN"
	}
	return formatMobileLog(entry.Time, level, message), nil
}

type mobileXrayWriter struct{ *lumberjack.Logger }

func (w mobileXrayWriter) Write(line string) error {
	// Xray 的消息已包含级别和行尾换行，统一格式并去除空行。
	level := "WARN"
	if prefix, message, ok := strings.Cut(line, "] "); ok && strings.HasPrefix(prefix, "[") {
		level = strings.ToUpper(strings.TrimPrefix(prefix, "["))
		if level == "WARNING" {
			level = "WARN"
		}
		line = message
	}
	_, err := w.Logger.Write(formatMobileLog(time.Now(), level, line))
	return err
}

var mobileLogRegistration sync.Once

func injectMobileLog(raw []byte, sharedLogPath string) ([]byte, error) {
	path := filepath.Join(filepath.Dir(sharedLogPath), "netmie-xray.log")
	if err := TrimMobileLog(path); err != nil {
		return nil, err
	}
	mobileLogRegistration.Do(func() {
		_ = xapp.RegisterHandlerCreator(xapp.LogType_File, func(_ xapp.LogType, opts xapp.HandlerCreatorOptions) (xlog.Handler, error) {
			return xlog.NewLogger(func() xlog.Writer {
				return mobileXrayWriter{&lumberjack.Logger{Filename: opts.Path, MaxSize: 2, MaxBackups: 1, MaxAge: 7}}
			}), nil
		})
	})
	return injectMobileLogConfig(raw, path)
}

func injectMobileLogConfig(raw []byte, path string) ([]byte, error) {
	var config map[string]any
	if err := json.Unmarshal(raw, &config); err != nil {
		return nil, err
	}
	config["log"] = map[string]any{"access": "none", "error": path, "loglevel": "warning"}
	return json.Marshal(config)
}
