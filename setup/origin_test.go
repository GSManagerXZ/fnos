package main

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestPublicOriginNormalization(t *testing.T) {
	for input, want := range map[string]string{
		"": "", " https://EXAMPLE.test:443/ ": "https://example.test",
		"http://[2001:0DB8::0001]:8443": "http://[2001:db8::1]:8443", "http://192.0.2.15:80": "http://192.0.2.15",
	} {
		if got, err := normalizeOrigin(input); err != nil || got != want {
			t.Fatalf("地址 %q：得到 %q、%v，期望 %q", input, got, err, want)
		}
	}
	for _, input := range []string{"//example.test", "https://u:pw@example.test", "https://example.test/a", "https://example.test?", "http://example.test:0", "http://127.1", "http://0x7f000001", "http://[fe80::1%25zone]", "http://[::ffff:c000:201]", "https://example.test\\@other.test"} {
		if _, err := normalizeOrigin(input); err == nil {
			t.Fatalf("不应接受外部地址 %q", input)
		}
	}
	path := filepath.Join(t.TempDir(), "origin")
	if got, err := readOrigin(path); err != nil || got != "" {
		t.Fatal("旧版没有外部地址文件时应启动默认内网入口")
	}
	for _, val := range []string{"https://example.test", ""} {
		if err := writeOrigin(path, val); err != nil {
			t.Fatal(err)
		}
		if got, err := readOrigin(path); err != nil || got != val {
			t.Fatalf("保存后重新读取得到 %q、%v，期望 %q", got, err, val)
		}
	}
	if got := originEnv("https://example.test"); !reflect.DeepEqual(got, []string{"GSM_PANEL_PUBLIC_ORIGIN=https://example.test", "GSM_PANEL_EXTERNAL_HTTPS=true"}) {
		t.Fatalf("HTTPS 外部来源环境不符：%v", got)
	}
	if got := originEnv(""); !reflect.DeepEqual(got, []string{"GSM_PANEL_PUBLIC_ORIGIN=", "GSM_PANEL_EXTERNAL_HTTPS=false"}) {
		t.Fatalf("恢复默认入口的环境不符：%v", got)
	}
}
