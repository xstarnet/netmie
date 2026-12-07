package v2ray

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	log "github.com/sirupsen/logrus"
	"gopkg.in/natefinch/lumberjack.v2"
)

func TestMobileLogFormatter(t *testing.T) {
	previous := mobileLogLocation.Load()
	t.Cleanup(func() { mobileLogLocation.Store(previous) })
	SetMobileLogTimezoneOffset(8 * 3600)
	entry := &log.Entry{
		Time:    time.Date(2026, 12, 6, 19, 51, 33, 0, time.UTC),
		Level:   log.WarnLevel,
		Message: "状态异常\n\n重试\n",
	}
	got, err := (MobileLogFormatter{}).Format(entry)
	if err != nil || string(got) != "2026-12-07 03:51:33 [WARN] 状态异常\n2026-12-07 03:51:33 [WARN] 重试\n" {
		t.Fatalf("日志格式错误：%q, %v", got, err)
	}
}

func TestMobileXrayWriter(t *testing.T) {
	previous := mobileLogLocation.Load()
	t.Cleanup(func() { mobileLogLocation.Store(previous) })
	SetMobileLogTimezoneOffset(-5 * 3600)
	path := filepath.Join(t.TempDir(), "xray.log")
	writer := mobileXrayWriter{&lumberjack.Logger{Filename: path}}
	defer writer.Close()
	if err := writer.Write("[Warning] 握手超时\n\n"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2} \[WARN\] 握手超时\n$`).Match(got) {
		t.Fatalf("Xray 日志格式错误：%q", got)
	}
}
