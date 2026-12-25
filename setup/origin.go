package main

import (
	"errors"
	"io"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

var originHostname = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*\.?$`)
var numericLastLabel = regexp.MustCompile(`(?:^|\.)(?:[0-9]+|0x[0-9a-f]*)\.?$`)

func normalizeOrigin(value string) (string, error) {
	value = strings.TrimSpace(value)
	invalid := errors.New("请输入完整的 HTTP 或 HTTPS 地址（可带端口），不要填写路径、查询参数或账号信息。")
	if value == "" {
		return "", nil
	}
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil ||
		strings.HasSuffix(u.Host, ":") || (u.Path != "" && u.Path != "/") || u.RawPath != "" || strings.ContainsAny(value, "?#%") {
		return "", invalid
	}
	host := strings.ToLower(u.Hostname())
	if strings.HasPrefix(u.Host, "[") {
		ip, err := netip.ParseAddr(host)
		if err != nil || !ip.Is6() || ip.Is4In6() {
			return "", invalid
		}
		host = "[" + ip.String() + "]"
	} else if len(host) > 254 || !originHostname.MatchString(host) {
		return "", invalid
	} else if numericLastLabel.MatchString(host) {
		// 浏览器会重写缩写、八进制等 IPv4 写法，造成面板精确来源校验失配。
		if ip, err := netip.ParseAddr(host); err != nil || !ip.Is4() {
			return "", invalid
		}
	}
	if p := u.Port(); p != "" {
		port, err := strconv.ParseUint(p, 10, 16)
		if err != nil || port == 0 {
			return "", invalid
		}
		if !(u.Scheme == "http" && port == 80 || u.Scheme == "https" && port == 443) {
			host += ":" + strconv.FormatUint(port, 10)
		}
	}
	return u.Scheme + "://" + host, nil
}

func originEnv(origin string) []string {
	return []string{"GSM_PANEL_PUBLIC_ORIGIN=" + origin, "GSM_PANEL_EXTERNAL_HTTPS=" + strconv.FormatBool(strings.HasPrefix(origin, "https://"))}
}

func readOrigin(path string) (string, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 || info.Size() > 512 {
		return "", errors.New("飞牛外部访问地址文件的类型、大小或权限无效")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 513))
	if err != nil {
		return "", err
	}
	origin, err := normalizeOrigin(string(data))
	if len(data) > 512 || err != nil || string(data) != origin+"\n" {
		return "", errors.New("飞牛外部访问地址文件内容无效")
	}
	return origin, nil
}

func writeOrigin(path, origin string) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".fnos-origin-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = io.WriteString(f, origin+"\n")
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err = errors.Join(err, closeErr); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
