package main

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestGatewayChecksActualUnixPeer(t *testing.T) {
	uid := uint32(os.Geteuid())
	type testCase struct {
		name string
		uid  uint32
		want bool
	}
	cases := []testCase{{"网关身份可连接", uid, true}, {"其他同机身份被拒绝", uid + 1, false}}
	if uid == 0 {
		cases = []testCase{{"飞牛 root 转发进程可连接", 712, true}}
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "gateway.sock")
			l, err := net.ListenUnix("unix", &net.UnixAddr{Net: "unix", Name: path})
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			_ = l.SetDeadline(time.Now().Add(time.Second))
			accepted := make(chan error, 1)
			go func() {
				conn, err := (gatewayListener{l, tc.uid}).Accept()
				if conn != nil {
					_ = conn.Close()
				}
				accepted <- err
			}()
			conn, err := net.Dial("unix", path)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if err := <-accepted; tc.want && err != nil || !tc.want && !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatalf("Unix 对端 UID 校验异常：%v", err)
			}
		})
	}
}

func TestBindGatewayDoesNotReplaceLiveOrForeignPaths(t *testing.T) {
	path := filepath.Join(t.TempDir(), "entry.sock")
	if err := os.WriteFile(path, []byte("保留"), 0o600); err != nil {
		t.Fatal(err)
	}
	uid := uint32(os.Geteuid())
	if l, err := bindGateway(path, uid); err == nil {
		_ = l.Close()
		t.Fatal("替换了非网关文件")
	}
	if bytes, err := os.ReadFile(path); err != nil || string(bytes) != "保留" {
		t.Fatal("原文件没有保留")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	l, err := bindGateway(path, uid)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("Socket 准入权限不符：%v, %v", info, err)
	}
	if replacement, err := bindGateway(path, uid); err == nil {
		_ = replacement.Close()
		t.Fatal("替换了仍在监听的网关")
	}
	l.SetUnlinkOnClose(false)
	_ = l.Close()
	replacement, err := bindGateway(path, uid)
	if err != nil {
		t.Fatalf("无法回收已退出的同一网关：%v", err)
	}
	_ = replacement.Close()
}
