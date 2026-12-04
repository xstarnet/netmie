package v2ray

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMobileSubscriptionIdentity(t *testing.T) {
	a := []byte(`{"timestamp":1,"outbounds":[{"tag":"proxy0","protocol":"shadowsocks","settings":{"servers":[{"address":"one.test","port":443,"method":"aes-128-gcm","password":"one"}]}},{"tag":"proxy1","protocol":"socks","settings":{"servers":[{"address":"two.test","port":1080}]}}]}`)
	b := []byte(`{"timestamp":2,"outbounds":[{"settings":{"servers":[{"port":1080,"address":"two.test"}]},"protocol":"socks","tag":"proxy0"},{"settings":{"servers":[{"password":"one","method":"aes-128-gcm","port":443,"address":"one.test"}]},"protocol":"shadowsocks","tag":"proxy1"}]}`)
	ai, err := MobileSubscriptionIdentity(a)
	if err != nil {
		t.Fatal(err)
	}
	bi, err := MobileSubscriptionIdentity(b)
	if err != nil || ai != bi {
		t.Fatal("仅时间戳、标签和顺序变化不应重载")
	}
	for _, pair := range [][2]string{{"one.test", "new.test"}, {"443", "8443"}, {`"one"`, `"changed"`}, {"aes-128-gcm", "aes-256-gcm"}} {
		changed := strings.Replace(string(a), pair[0], pair[1], 1)
		identity, err := MobileSubscriptionIdentity([]byte(changed))
		if err != nil || identity == ai {
			t.Fatalf("未识别参数变化 %s", pair[0])
		}
	}
	for _, raw := range []string{`{`, `{}`, `{"outbounds":[{"protocol":"freedom"}]}`, `{"outbounds":[null]}`} {
		if _, err := MobileSubscriptionIdentity([]byte(raw)); err == nil {
			t.Fatalf("接受无效订阅 %s", raw)
		}
	}
	if err := ValidateMobileSubscription(a, true); err != nil {
		t.Fatal(err)
	}
	if err := ValidateMobileSubscription([]byte(strings.Replace(string(a), "aes-128-gcm", "invalid-cipher", 1)), true); err == nil {
		t.Fatal("接受无效加密方式")
	}
}

func TestFetchMobileSubscription(t *testing.T) {
	count := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cache-Control") != "no-cache, no-store" {
			t.Error("缺少禁用缓存请求头")
		}
		count++
		fmt.Fprintf(w, `{"encrypted":true,"data":"version%d"}`, count)
	}))
	defer server.Close()
	for i := 1; i <= 2; i++ {
		result, err := fetchMobileSubscription(context.Background(), server.Client(), server.URL)
		if err != nil || result != fmt.Sprintf("version%d", i) {
			t.Fatalf("未读取最新订阅: %q %v", result, err)
		}
	}
	for _, test := range []struct {
		status int
		body   string
	}{{503, `{}`}, {200, `{"encrypted":false,"data":"cleartext"}`}, {200, `{"encrypted":true,"data":""}`}, {200, `{`}, {200, strings.Repeat("x", (2<<20)+1)}} {
		t.Run(fmt.Sprint(test.status, len(test.body)), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(test.status); fmt.Fprint(w, test.body) }))
			defer server.Close()
			if _, err := fetchMobileSubscription(context.Background(), server.Client(), server.URL); err == nil {
				t.Fatal("接受失败或无效响应")
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := fetchMobileSubscription(ctx, server.Client(), server.URL); err == nil {
		t.Fatal("断开后仍继续刷新")
	}
}

func TestReloadMobileSubscriptionRollback(t *testing.T) {
	for _, tc := range []struct {
		name          string
		writeFail     bool
		startFailures int
		wantStarts    int
		wantData      string
		wantErr       bool
	}{
		{"成功", false, 0, 1, "new", false},
		{"写入失败保持连接", true, 0, 0, "old", true},
		{"启动失败回滚", false, 1, 2, "old", true},
		{"回滚失败保留原文件", false, 2, 2, "old", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := "old"
			starts := 0
			err := ReloadMobileSubscription([]byte("old"), []byte("new"), func(raw []byte) error {
				if tc.writeFail {
					return fmt.Errorf("disk full")
				}
				data = string(raw)
				return nil
			}, func() error {
				starts++
				if starts <= tc.startFailures {
					return fmt.Errorf("start failed")
				}
				return nil
			})
			if (err != nil) != tc.wantErr || starts != tc.wantStarts || data != tc.wantData {
				t.Fatalf("data=%s starts=%d err=%v", data, starts, err)
			}
		})
	}
}
