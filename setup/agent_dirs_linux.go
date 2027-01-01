package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

func rootDir(path string) (os.FileMode, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, err
	}
	if !info.IsDir() || info.Sys().(*syscall.Stat_t).Uid != 0 {
		return 0, fmt.Errorf("%s 不是 root 持有的真实目录，未修改", path)
	}
	return info.Mode(), nil
}

func prepareAgentDirs(root string) error {
	// 从根目录核对每一级父目录，避免由链接或其他身份可写的父目录重定向。
	for _, name := range []string{"", "etc", "run", "var", "var/lib", "var/lib/gsm-node"} {
		path := filepath.Join(root, name)
		mode, err := rootDir(path)
		if err != nil {
			return err
		}
		if mode.Perm()&0o022 != 0 {
			return fmt.Errorf("%s 可被其他身份改写，未修改", path)
		}
	}
	for _, name := range []string{"etc/gsm", "etc/gsm/file-manager", "run/gsm-file-manager", "var/lib/gsm-node/container-files"} {
		if err := prepareAgentDir(filepath.Join(root, name)); err != nil {
			return err
		}
	}
	return nil
}

func prepareAgentDir(path string) error {
	mode, err := rootDir(path)
	if err == nil {
		if mode.Perm()&0o022 == 0 {
			return nil
		}
		if mode != os.ModeDir|0o777 {
			return fmt.Errorf("%s 的权限为 %04o，未修改非预期目录", path, mode.Perm())
		}
		// 旧入口可能留下空的 0777 目录。只 rmdir，不接管其内容，也不删除挂载点。
		if err := syscall.Rmdir(path); err != nil {
			return fmt.Errorf("无法安全替换 %s 的空目录；保留原目录：%w", path, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// 部分飞牛存储上 mkdir(0777) 不按预期收紧为 0755，直接请求所需权限。
	if err := os.Mkdir(path, 0o755); err != nil {
		return err
	}
	// 仅设置刚创建的对象；也让严格的继承 umask 不会挡住非 root 服务的目录遍历。
	if err := os.Chmod(path, 0o755); err != nil {
		return err
	}
	mode, err = rootDir(path)
	if err != nil {
		return err
	}
	if mode.Perm() != 0o755 {
		return fmt.Errorf("%s 创建后的实际权限为 %04o，预期 0755", path, mode.Perm())
	}
	return nil
}
