package main

import (
	"context"
	"errors"
	"html/template"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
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
	}, maintenance{})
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
		func(string, string) bool { t.Fatal("读取入口不能创建管理员"); return false }, maintenance{})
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

func TestMaintenanceWritesRequireAdminAndCSRF(t *testing.T) {
	path := filepath.Join(t.TempDir(), "origin")
	var written int
	var audit []string
	p, err := newSetupPage(template.Must(template.New("test").Parse(`{{.State}}|{{.PanelURL}}|{{.SavedOrigin}}|{{.OriginPending}}|{{.Success}}|{{.Message}}`)), 2080,
		func() bool { return true }, func() (bool, error) { return true, nil },
		func(string, string) bool { t.Fatal("维护不能初始化账号"); return false }, maintenance{
			activeOrigin: "https://old.example", originPath: path,
			validate: func(_ context.Context, origin string) error {
				if origin == "https://rejected.example" {
					return errors.New("模拟面板拒绝")
				}
				written++
				return nil
			},
			adminCommand: func(_ context.Context, id int64, password string) ([]adminAccount, error) {
				switch id {
				case 0:
					return []adminAccount{{5, "面板管理员"}}, nil
				case 5:
					if password != "fixture-password-1" {
						t.Error("传给命令的密码与提交不一致")
					}
					return nil, nil
				case 7:
					return nil, errResetUnknown
				}
				return nil, errAdminMissing
			},
			audit: func(uid uint64, operation string, _ int64, outcome string) {
				if uid != 1000 {
					t.Error("审计未携带实际飞牛管理员身份")
				}
				audit = append(audit, operation+":"+outcome)
			},
		})
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, site, isAdmin string, form url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, setupPath, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("X-Trim-Userid", "1000")
		r.Header.Set("X-Trim-Isadmin", isAdmin)
		r.Header.Set("Sec-Fetch-Site", site)
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		return w
	}
	post := func(form url.Values) *httptest.ResponseRecorder {
		form.Set("csrf", p.token(1000))
		return call(http.MethodPost, "same-origin", "true", form)
	}
	get := func() string { return call(http.MethodGet, "same-origin", "true", nil).Body.String() }
	if err := writeOrigin(path, "https://old.example"); err != nil {
		t.Fatal(err)
	}
	originForm := func(value, old string) url.Values {
		return url.Values{"action": {"save-origin"}, "origin": {value}, "expectedOrigin": {old}}
	}
	form := originForm("https://new.example", "https://old.example")
	form.Set("csrf", p.token(1000))
	if got := call(http.MethodPost, "same-origin", "false", form).Code; got != http.StatusForbidden {
		t.Fatalf("非管理员请求得到 %d", got)
	}
	if got := call(http.MethodPost, "cross-site", "true", form).Code; got != http.StatusForbidden {
		t.Fatalf("跨站请求得到 %d", got)
	}
	form.Set("csrf", p.token(1001))
	if got := call(http.MethodPost, "same-origin", "true", form).Code; got != http.StatusForbidden {
		t.Fatalf("其他用户的 CSRF 令牌得到 %d", got)
	}
	if got := post(originForm("https://rejected.example", "https://old.example")).Code; got != http.StatusServiceUnavailable {
		t.Fatalf("面板拒绝新配置时得到 %d", got)
	}
	if current, err := readOrigin(path); err != nil || current != "https://old.example" {
		t.Fatal("面板拒绝配置时覆盖了原值")
	}
	var wg sync.WaitGroup
	statuses := make(chan int, 2)
	start := make(chan struct{})
	for _, value := range []string{"https://first.example", "https://second.example"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			statuses <- post(originForm(value, "https://old.example")).Code
		}()
	}
	close(start)
	wg.Wait()
	first, second := <-statuses, <-statuses
	if written != 1 || !(first == 303 && second == 409 || first == 409 && second == 303) {
		t.Fatalf("并发提交没有核对原值：写入 %d 次，响应 %d 和 %d", written, first, second)
	}
	if body := get(); !strings.HasPrefix(body, "ready|https://old.example|") || !strings.Contains(body, "|true|true|外部访问地址已保存。") {
		t.Fatalf("已生效和待生效地址混淆：%s", body)
	}
	current, err := readOrigin(path)
	if err != nil || post(originForm("", current)).Code != 303 {
		t.Fatal("无法清除外部来源")
	}
	for _, tc := range []struct {
		id, password, confirm string
		code                  int
	}{
		{"5", "fixture-password-1", "fixture-password-2", 400},
		{"5", "fixture\x1bpassword", "fixture\x1bpassword", 400},
		{"6", "fixture-password-1", "fixture-password-1", 409},
		{"7", "fixture-password-1", "fixture-password-1", 503},
		{"5", "fixture-password-1", "fixture-password-1", 303},
	} {
		resp := post(url.Values{"action": {"reset-password"}, "accountId": {tc.id}, "password": {tc.password}, "confirm": {tc.confirm}})
		if resp.Code != tc.code || strings.Contains(resp.Body.String(), tc.password) {
			t.Fatalf("重置回执不符：%d，应该 %d；响应不得回显密码", resp.Code, tc.code)
		}
	}
	if body := get(); !strings.Contains(body, "管理员密码已重置") || strings.Contains(get(), "管理员密码已重置") {
		t.Fatal("密码重置回执未在重定向的 GET 上消耗")
	}
	if want := "saveFnosPublicOrigin:failure,saveFnosPublicOrigin:success,saveFnosPublicOrigin:success,resetFnosAdminPassword:failure,resetFnosAdminPassword:unknown,resetFnosAdminPassword:success"; strings.Join(audit, ",") != want {
		t.Fatalf("审计记录不符：%v", audit)
	}
}
