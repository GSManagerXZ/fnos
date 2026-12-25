package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestAdminTerminalListContract(t *testing.T) {
	rows, err := parseAdminList("选择要重置密码的超级管理账号：\r\n  43. \"包含 \"\\\"\"\r\n  1. \"目标账号\"\r\n")
	if err == nil || rows != nil {
		t.Fatal("不应接受截断或损坏的维护命令输出")
	}
	rows, err = parseAdminList("选择要重置密码的超级管理账号：\r\n  43. \"引号\\\"及空格\"\r\n  1. \"目标账号\"\r\n")
	if err != nil || len(rows) != 2 || rows[0].ID != 43 || rows[0].Username != `引号"及空格` || rows[1].ID != 1 {
		t.Fatalf("未按格式解析管理员列表：%v，%v", rows, err)
	}
}

func TestPanelMaintenanceWithImageBinary(t *testing.T) {
	binary := os.Getenv("GSM_FNOS_TEST_PANEL")
	if binary == "" {
		t.Skip("设置 GSM_FNOS_TEST_PANEL 可用隔离的原版面板程序验证")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	dataDir := t.TempDir()
	const user, oldPassword, newPassword = "测试管理", "fixture-admin-start", `含多字节及空格 new $password` + "\t!"
	const origin = "https://panel.example.test:8443"
	t.Setenv("GSM_PANEL_DATA_DIR", dataDir)
	t.Setenv("GSM_PANEL_IMAGE_MANAGED", "true")
	t.Setenv("GSM_STEAM_CM_DISABLE", "1")
	init := exec.CommandContext(ctx, binary, "init-admin", "--if-needed")
	init.Stdin = strings.NewReader(user + "\n" + oldPassword + "\n")
	if err := init.Run(); err != nil {
		t.Fatalf("真实面板程序初始化失败：%v", err)
	}
	probe := exec.CommandContext(ctx, binary, "check-network", "--public-origin")
	probe.Env = append(os.Environ(), originEnv(origin)...)
	if err := probe.Run(); err != nil {
		t.Fatalf("现有面板 CLI 未接受外部访问来源：%v", err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	panel := exec.CommandContext(ctx, binary)
	panel.Env = append(append(os.Environ(), originEnv(origin)...), "GSM_PANEL_LISTEN="+addr)
	if err := panel.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = panel.Process.Signal(os.Interrupt); _ = panel.Wait() }()
	client := &http.Client{Timeout: time.Second}
	url := "http://" + addr
	ready := false
	for i := 0; i < 60 && ctx.Err() == nil; i++ {
		res, err := client.Get(url + "/api/v1/health")
		if err == nil {
			_ = res.Body.Close()
			if res.StatusCode == 200 {
				ready = true
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !ready {
		t.Fatal("隔离面板未就绪")
	}
	request := func(method, path, from, password string, cookie *http.Cookie) *http.Response {
		t.Helper()
		var body []byte
		if password != "" {
			body, _ = json.Marshal(map[string]string{"username": user, "password": password})
		}
		r, err := http.NewRequestWithContext(ctx, method, url+path, strings.NewReader(string(body)))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", from)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		res, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		return res
	}
	login := func(origin, password string) *http.Response {
		return request("POST", "/api/v1/auth/login", origin, password, nil)
	}
	if res := login("https://other.test:8443", oldPassword); res.StatusCode != 403 {
		t.Fatalf("错误来源没有被拒绝：%d", res.StatusCode)
	}
	res := login(origin, oldPassword)
	cookies := res.Cookies()
	if res.StatusCode != 200 || len(cookies) != 1 || !cookies[0].Secure {
		t.Fatalf("配置的外部 HTTPS 来源登录或 Secure Cookie 检查失败：%d", res.StatusCode)
	}
	if res := request("GET", "/api/v1/me/audit", origin, "", cookies[0]); res.StatusCode != 200 {
		t.Fatalf("重置前旧会话不工作：%d", res.StatusCode)
	}
	admins, err := panelAdminCommand(ctx, binary, 0, "")
	if err != nil || len(admins) != 1 || admins[0].Username != user {
		t.Fatalf("无法用镜像内已有维护命令读取账号：%v，%v", admins, err)
	}
	if _, err := panelAdminCommand(ctx, binary, admins[0].ID+1, newPassword); !errors.Is(err, errAdminMissing) {
		t.Fatal("非管理员编号没有被维护入口拒绝")
	}
	if _, err := panelAdminCommand(ctx, binary, admins[0].ID, newPassword); err != nil {
		t.Fatalf("无法通过原版维护命令完成重置：%v", err)
	}
	if res := request("GET", "/api/v1/me/audit", origin, "", cookies[0]); res.StatusCode != 401 {
		t.Fatalf("重置后旧会话未失效：%d", res.StatusCode)
	}
	if res := login(origin, oldPassword); res.StatusCode != 401 {
		t.Fatalf("重置后原密码仍可用：%d", res.StatusCode)
	}
	if res := login(origin, newPassword); res.StatusCode != 200 {
		t.Fatalf("重置后新密码不能登录：%d", res.StatusCode)
	}
}
