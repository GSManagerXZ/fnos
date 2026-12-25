package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	chooseAdmin = "输入对应账号编号（回车取消）："
	confirmPass = "再次输入新密码确认（输入显示为星号，回车取消）："
	maxOutput   = 256 << 10
)

func ioctl(fd uintptr, request uint, arg unsafe.Pointer) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(request), uintptr(arg))
	if errno != 0 {
		return errno
	}
	return nil
}

func startPanelTerminal(ctx context.Context, binary string, args ...string) (*panelTerminal, error) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, err
	}
	var keep bool
	defer func() {
		if !keep {
			_ = master.Close()
		}
	}()
	var unlock, tty uint32
	if err := ioctl(master.Fd(), syscall.TIOCSPTLCK, unsafe.Pointer(&unlock)); err != nil {
		return nil, err
	}
	if err := ioctl(master.Fd(), syscall.TIOCGPTN, unsafe.Pointer(&tty)); err != nil {
		return nil, err
	}
	slave, err := os.OpenFile("/dev/pts/"+strconv.FormatUint(uint64(tty), 10), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, err
	}
	defer slave.Close()
	var term syscall.Termios
	if err := ioctl(slave.Fd(), syscall.TCGETS, unsafe.Pointer(&term)); err != nil {
		return nil, err
	}
	term.Lflag &^= syscall.ECHO | syscall.ECHONL
	if err := ioctl(slave.Fd(), syscall.TCSETS, unsafe.Pointer(&term)); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	keep = true
	return &panelTerminal{master, bufio.NewReader(master), cmd}, nil
}

type panelTerminal struct {
	master *os.File
	reader *bufio.Reader
	cmd    *exec.Cmd
}

func (t *panelTerminal) close() {
	_ = t.cmd.Process.Kill()
	_ = t.cmd.Wait()
	_ = t.master.Close()
}

func (t *panelTerminal) until(suffix string) ([]byte, error) {
	var output []byte
	for len(output) < maxOutput {
		b, err := t.reader.ReadByte()
		if err != nil {
			return nil, err
		}
		output = append(output, b)
		if bytes.HasSuffix(output, []byte(suffix)) {
			return output[:len(output)-len(suffix)], nil
		}
	}
	return nil, errors.New("面板维护命令未返回可识别的提示")
}

func (t *panelTerminal) password(ctx context.Context, password string) error {
	for {
		var term syscall.Termios
		if err := ioctl(t.master.Fd(), syscall.TCGETS, unsafe.Pointer(&term)); err != nil {
			return err
		}
		// 提示先于 MakeRaw 输出，须等无回显原始模式，避免行模式改写密钥输入。
		if term.Lflag&(syscall.ICANON|syscall.ECHO|syscall.ISIG) == 0 {
			_, err := io.WriteString(t.master, password+"\n")
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func (t *panelTerminal) finish() (string, error) {
	output, readErr := io.ReadAll(io.LimitReader(t.reader, maxOutput+1))
	if len(output) > maxOutput || readErr != nil && !errors.Is(readErr, syscall.EIO) {
		return "", errors.New("无法核对面板维护命令的输出")
	}
	if err := t.cmd.Wait(); err != nil {
		return "", err
	}
	return strings.TrimSpace(string(output)), nil
}

func parseAdminList(output string) ([]adminAccount, error) {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) < 2 || strings.TrimSpace(lines[0]) != "选择要重置密码的超级管理账号：" {
		return nil, errors.New("面板维护命令的管理员列表格式不兼容")
	}
	list := make([]adminAccount, 0, len(lines)-1)
	for _, line := range lines[1:] {
		idRaw, nameRaw, ok := strings.Cut(strings.TrimSpace(line), ". ")
		id, idErr := strconv.ParseInt(idRaw, 10, 64)
		name, nameErr := strconv.Unquote(nameRaw)
		if !ok || idErr != nil || id <= 0 || nameErr != nil || name == "" {
			return nil, errors.New("面板维护命令的管理员条目格式不兼容")
		}
		list = append(list, adminAccount{ID: id, Username: name})
	}
	return list, nil
}

func panelAdminCommand(ctx context.Context, binary string, id int64, password string) ([]adminAccount, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	t, err := startPanelTerminal(ctx, binary, "reset-admin-password")
	if err != nil {
		return nil, err
	}
	defer t.close()
	output, err := t.until(chooseAdmin)
	if err != nil {
		return nil, err
	}
	admins, err := parseAdminList(string(output))
	if err != nil {
		return nil, err
	}
	if id == 0 {
		if _, err := io.WriteString(t.master, "\n"); err != nil {
			return nil, err
		}
		result, err := t.finish()
		if err != nil || result != "已取消密码重置。" {
			return nil, errors.New("读取管理员列表后，无法确认维护命令已正常退出")
		}
		return admins, nil
	}
	for _, account := range admins {
		if account.ID != id {
			continue
		}
		quoted := strconv.Quote(account.Username)
		if _, err := fmt.Fprintln(t.master, id); err != nil {
			return nil, err
		}
		if _, err := t.until("为 " + quoted + " 输入新密码（12 到 128 个字符，输入显示为星号，回车取消）："); err != nil {
			return nil, err
		}
		if err := t.password(ctx, password); err != nil {
			return nil, err
		}
		if _, err := t.until(confirmPass); err != nil {
			return nil, err
		}
		if err := t.password(ctx, password); err != nil {
			return nil, errResetUnknown
		}
		result, err := t.finish()
		if err != nil || !strings.HasSuffix(result, "已重置 "+quoted+" 的密码，原浏览器会话已失效。") {
			return nil, errResetUnknown
		}
		return nil, nil
	}
	return nil, errAdminMissing
}
