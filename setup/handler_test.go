package main

import (
	"html/template"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestSetupRequiresAdminSameOriginAndToken(t *testing.T) {
	var created atomic.Int32
	p, err := newSetupPage(template.Must(template.New("test").Parse(`{{.State}} {{.CSRF}}`)), 2080, func() bool { return true }, func() (bool, error) {
		return created.Load() != 0, nil
	}, func(name, secret string) bool {
		if name != "test-admin" || secret != "fixture-password-1" {
			t.Error("错误转发了初始化输入")
		}
		created.Add(1)
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	post := func(admin, site, csrf, pass string) int {
		payload := url.Values{"csrf": {csrf}, "username": {"test-admin"}, "password": {pass}, "confirm": {pass}}
		r := httptest.NewRequest(http.MethodPost, setupPath, strings.NewReader(payload.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("X-Trim-Userid", "1000")
		r.Header.Set("X-Trim-Isadmin", admin)
		if site != "" {
			r.Header.Set("Sec-Fetch-Site", site)
		}
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		return w.Code
	}
	for _, tc := range []struct {
		admin, site, token, pass string
		want                     int
	}{
		{"false", "same-origin", p.token(1000), "fixture-password-1", http.StatusForbidden},
		{"true", "cross-site", p.token(1000), "fixture-password-1", http.StatusForbidden},
		{"true", "same-origin", p.token(1001), "fixture-password-1", http.StatusForbidden},
		{"true", "same-origin", "missing", "fixture-password-1", http.StatusForbidden},
		{"true", "same-origin", p.token(1000), "short", http.StatusBadRequest},
		{"true", "same-origin", p.token(1000), "fixture\npassword", http.StatusBadRequest},
	} {
		if got := post(tc.admin, tc.site, tc.token, tc.pass); got != tc.want {
			t.Fatalf("拒绝条件得到 %d，期望 %d", got, tc.want)
		}
	}
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if status := post("true", "", p.token(1000), "fixture-password-1"); status != http.StatusSeeOther {
				t.Errorf("并发初始化回执异常：%d", status)
			}
		}()
	}
	wg.Wait()
	if got := created.Load(); got != 1 {
		t.Fatalf("只能创建一次，实际 %d 次", got)
	}
}

func TestSingleEntryOnlyOpensReadyPanel(t *testing.T) {
	var initialized, ready bool
	p, err := newSetupPage(template.Must(template.New("test").Parse(`{{.State}} {{.PanelPort}}`)), 42080,
		func() bool { return ready }, func() (bool, error) { return initialized, nil },
		func(string, string) bool { t.Fatal("读取入口不能创建管理员"); return false })
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, admin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("X-Trim-Userid", "1000")
		r.Header.Set("X-Trim-Isadmin", admin)
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		return w
	}
	for _, tc := range []struct {
		initialized, ready bool
		want               string
	}{
		{false, false, "setup 0"},
		{true, false, "retry 0"},
		{true, true, "ready 42080"},
		{true, false, "retry 0"},
	} {
		initialized, ready = tc.initialized, tc.ready
		if w := request(http.MethodGet, setupPath, "true"); w.Code != http.StatusOK || w.Body.String() != tc.want {
			t.Fatalf("单入口状态错误：得到 %d %q，期望 200 %q", w.Code, w.Body.String(), tc.want)
		}
	}
	if w := request(http.MethodGet, openScriptPath, "true"); w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/javascript") || w.Body.String() != openScript {
		t.Fatal("就绪跳转脚本返回错误")
	}
	if w := request(http.MethodGet, openScriptPath, "false"); w.Code != http.StatusForbidden {
		t.Fatal("普通账号不应从初始化入口读取脚本")
	}
	if w := request(http.MethodPost, openScriptPath, "true"); w.Code != http.StatusMethodNotAllowed {
		t.Fatal("跳转脚本路径不应接受 POST")
	}
	if w := request(http.MethodGet, setupPath+"?port=9999", "true"); w.Code != http.StatusNotFound {
		t.Fatal("初始化入口不应接受外部提供的跳转参数")
	}
}
