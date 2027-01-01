package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPrepareAgentDirs(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("需要容器初始化身份核对真实的 root 属主")
	}
	for _, test := range []string{"首次启动", "替换旧空目录", "保留安全目录", "拒绝不安全的已有内容", "拒绝符号链接", "拒绝普通文件", "拒绝非 root 属主", "拒绝不安全的父路径"} {
		t.Run(test, func(t *testing.T) {
			root := t.TempDir()
			for _, name := range []string{"etc", "run", "var/lib/gsm-node"} {
				if err := os.MkdirAll(filepath.Join(root, name), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			slot := filepath.Join(root, "var/lib/gsm-node/container-files")
			saved := filepath.Join(slot, "active.json")
			var wantErr bool
			switch test {
			case "替换旧空目录", "保留安全目录", "拒绝不安全的已有内容", "拒绝非 root 属主":
				if err := os.Mkdir(slot, 0o755); err != nil {
					t.Fatal(err)
				}
				if test == "拒绝非 root 属主" {
					if err := os.Chown(slot, 18601, -1); err != nil {
						t.Fatal(err)
					}
					wantErr = true
				}
				if test != "保留安全目录" && test != "拒绝非 root 属主" {
					if err := os.Chmod(slot, 0o777); err != nil {
						t.Fatal(err)
					}
				}
				if test == "保留安全目录" || test == "拒绝不安全的已有内容" {
					if err := os.WriteFile(saved, []byte("保留"), 0o644); err != nil {
						t.Fatal(err)
					}
					wantErr = test == "拒绝不安全的已有内容"
				}
			case "拒绝符号链接":
				if err := os.Symlink(filepath.Join(root, "run"), slot); err != nil {
					t.Fatal(err)
				}
				wantErr = true
			case "拒绝普通文件":
				if err := os.WriteFile(slot, []byte("保留"), 0o644); err != nil {
					t.Fatal(err)
				}
				wantErr = true
			case "拒绝不安全的父路径":
				if err := os.Chmod(filepath.Dir(slot), 0o777); err != nil {
					t.Fatal(err)
				}
				wantErr = true
			}
			if err := prepareAgentDirs(root); (err != nil) != wantErr {
				t.Fatalf("准备结果不符：%v", err)
			}
			if test == "保留安全目录" || test == "拒绝不安全的已有内容" {
				if content, err := os.ReadFile(saved); err != nil || string(content) != "保留" {
					t.Fatalf("没有保留已有提交记录：%q，%v", content, err)
				}
			}
			if wantErr {
				return
			}
			for _, path := range []string{slot, filepath.Join(root, "etc/gsm"), filepath.Join(root, "etc/gsm/file-manager"), filepath.Join(root, "run/gsm-file-manager")} {
				if mode, err := rootDir(path); err != nil || mode.Perm() != 0o755 {
					t.Fatalf("%s 未设为 root 持有的 0755 目录：%v，%v", path, mode, err)
				}
			}
			if err := prepareAgentDirs(root); err != nil {
				t.Fatalf("重复启动失败：%v", err)
			}
		})
	}
}
