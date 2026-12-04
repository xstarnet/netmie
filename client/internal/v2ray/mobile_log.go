package v2ray

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sync"

	xapp "github.com/xtls/xray-core/app/log"
	xlog "github.com/xtls/xray-core/common/log"
	"gopkg.in/natefinch/lumberjack.v2"
)

const mobileLogTail = 256 << 10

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

type mobileXrayWriter struct{ *lumberjack.Logger }

func (w mobileXrayWriter) Write(line string) error {
	_, err := w.Logger.Write([]byte(line + "\n"))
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
