package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

//go:embed web/setup.html
var pageSource string

const (
	panelUser  = 18600
	panelHome  = "/var/lib/gsm-panel"
	originFile = panelHome + "/fnos-public-origin"
	panelBin   = "/usr/local/bin/gsm-panel"
	policy     = "/usr/local/bin/unsigned-plugins.lock"
	socket     = "/fnos/target/setup.sock"
	gateway    = "/fnos/etc/gsmanager-gateway"
	panelIPv6  = "/fnos/etc/gsmanager-panel-ipv6"
)

type gatewayListener struct {
	*net.UnixListener
	uid uint32
}

func (l gatewayListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.AcceptUnix()
		if err != nil {
			return nil, err
		}
		raw, err := conn.SyscallConn()
		if err == nil {
			var peer *syscall.Ucred
			var credentialErr error
			err = raw.Control(func(fd uintptr) {
				peer, credentialErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
			})
			// 飞牛的 trim_http_cgi 以 root 转发 /app/；部分入口使用专用网关账户直连。
			if err == nil && credentialErr == nil && peer != nil && (peer.Uid == 0 || peer.Uid == l.uid) {
				return conn, nil
			}
		}
		_ = conn.Close()
	}
}

func panelStatus(port uint16) (bool, error) {
	client := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/api/v1/health", port))
	if err != nil {
		return false, err
	}
	defer res.Body.Close()
	var health struct {
		Status      string
		Initialized *bool
		WebReady    bool
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&health) != nil ||
		health.Status != "ready" || !health.WebReady || health.Initialized == nil {
		return false, errors.New("容器面板尚未就绪")
	}
	return *health.Initialized, nil
}

func serve(uid uint32, port uint16) error {
	if os.Geteuid() != panelUser || os.Getegid() != panelUser {
		return errors.New("初始化网关没有降为普通容器账户")
	}
	file := os.NewFile(3, "飞牛统一网关")
	listener, err := net.FileListener(file)
	_ = file.Close()
	if err != nil {
		return err
	}
	defer listener.Close()
	unix, ok := listener.(*net.UnixListener)
	if !ok {
		return errors.New("网关没有收到 Unix Socket")
	}
	page, err := template.New("setup").Parse(pageSource)
	if err != nil {
		return err
	}
	handler, err := newSetupPage(page, port, func() bool {
		initialized, err := panelStatus(port)
		return err == nil && initialized
	}, func() (bool, error) { return panelStatus(port) }, func(name, password string) bool {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		command := exec.CommandContext(ctx, panelBin, "init-admin", "--if-needed")
		// 密码只经匿名管道交给同身份面板进程，不进入参数、环境或日志。
		command.Stdin = strings.NewReader(name + "\n" + password + "\n")
		return command.Run() == nil
	}, maintenance{
		activeOrigin: os.Getenv("GSM_PANEL_PUBLIC_ORIGIN"), originPath: originFile,
		adminCommand: func(ctx context.Context, id int64, password string) ([]adminAccount, error) {
			accounts, err := panelAdminCommand(ctx, panelBin, id, password)
			if err != nil && !errors.Is(err, errAdminMissing) && !errors.Is(err, errResetUnknown) {
				fmt.Fprintln(os.Stderr, "飞牛管理入口无法与面板交互式维护命令完成预期握手。")
			}
			return accounts, err
		},
		validate: func(ctx context.Context, origin string) error {
			err := checkPanelOrigin(ctx, origin)
			if err != nil {
				fmt.Fprintln(os.Stderr, "飞牛管理入口无法通过面板 check-network 核对配置。")
			}
			return err
		},
		audit: func(uid uint64, operation string, id int64, outcome string) {
			fmt.Fprintf(os.Stderr, "飞牛应用维护：管理员 UID=%d 操作=%s 目标面板账号=%d 结果=%s\n", uid, operation, id, outcome)
		},
	})
	if err != nil {
		return err
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 8 * time.Second,
		WriteTimeout: 42 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 16 << 10}
	return server.Serve(gatewayListener{unix, uid})
}

func parseGatewayUID(value string) (uint32, error) {
	uid, err := strconv.ParseUint(value, 10, 32)
	if err != nil || uid == 0 || uid == panelUser || uid == 18601 || uid == 18602 || uid == 18603 || uid == 4294967295 {
		return 0, errors.New("飞牛网关与容器运行身份没有隔离")
	}
	return uint32(uid), nil
}

func readGatewayUID() (uint32, error) {
	info, err := os.Lstat(gateway)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o022 != 0 || info.Size() > 12 {
		return 0, errors.New("飞牛尚未提供有效的网关身份配置")
	}
	value, err := os.ReadFile(gateway)
	if err != nil {
		return 0, err
	}
	return parseGatewayUID(strings.TrimSuffix(string(value), "\n"))
}

func bindGateway(path string, uid uint32) (*net.UnixListener, error) {
	info, err := os.Lstat(path)
	if err == nil {
		if info.Mode()&os.ModeSocket == 0 || info.Sys().(*syscall.Stat_t).Uid != uid {
			return nil, errors.New("飞牛网关路径已被其他文件占用，未覆盖")
		}
		conn, dialErr := net.DialTimeout("unix", path, time.Second)
		if dialErr == nil {
			_ = conn.Close()
			return nil, errors.New("同一个飞牛网关已在运行，未替换")
		}
		if !errors.Is(dialErr, syscall.ECONNREFUSED) {
			return nil, fmt.Errorf("无法核对旧飞牛网关：%w", dialErr)
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	// 在容器初始化阶段创建仅由飞牛网关账户可连接的 Socket；请求处理不使用 root。
	old := syscall.Umask(0o177)
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	syscall.Umask(old)
	if err != nil {
		return nil, err
	}
	if err := os.Chown(path, int(uid), -1); err != nil {
		_ = l.Close()
		return nil, err
	}
	return l, nil
}

func panelListenAddress(flag string, port uint16) (string, string, error) {
	info, err := os.Lstat(flag)
	network, host := "tcp4", "0.0.0.0"
	if err == nil {
		if !info.Mode().IsRegular() || info.Mode().Perm()&0o022 != 0 || info.Size() != 0 {
			return "", "", errors.New("面板 IPv6 配置无效，请在飞牛应用中心重新选择")
		}
		network, host = "tcp", "::"
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", "", fmt.Errorf("无法读取面板 IPv6 配置：%w", err)
	}
	return network, net.JoinHostPort(host, strconv.Itoa(int(port))), nil
}

func launch(port uint16) error {
	if os.Geteuid() != 0 {
		return errors.New("一体镜像须由容器初始化账户启动，再降权运行各组件")
	}
	uid, err := readGatewayUID()
	if err != nil {
		return err
	}
	network, listen, err := panelListenAddress(panelIPv6, port)
	if err != nil {
		return err
	}
	checks := [][2]string{{network, listen}, {"tcp4", "127.0.0.1:4941"}}
	for _, check := range checks {
		listener, err := net.Listen(check[0], check[1])
		if err != nil {
			return fmt.Errorf("无法监听宿主机端口 %s；请检查端口占用后重试：%w", check[1], err)
		}
		_ = listener.Close()
	}
	if err := prepareAgentDirs("/"); err != nil {
		return fmt.Errorf("准备容器 Agent 管理目录失败；请核对报错路径后重试：%w", err)
	}
	if err := os.WriteFile(policy, []byte("locked-v1\n"), 0o644); err != nil {
		return fmt.Errorf("写入容器内签名插件策略失败：%w", err)
	}
	_ = os.Setenv("GSM_PANEL_PLUGIN_POLICY_PATH", policy)
	_ = os.Setenv("GSM_PANEL_DATA_DIR", panelHome)
	_ = os.Setenv("GSM_PANEL_IMAGE_MANAGED", "true")
	_ = os.Setenv("HOME", panelHome)
	// FPK 只管理部署时的外部来源。配置由面板账户读取，启动包装不以 root 打开卷内可写文件。
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	output, originErr := panelIdentity(ctx, os.Args[0], "read-origin").Output()
	cancel()
	origin, parseErr := normalizeOrigin(string(output))
	if originErr != nil || parseErr != nil || string(output) != origin+"\n" {
		fmt.Fprintln(os.Stderr, "无法读取飞牛外部访问地址；先使用默认内网地址启动，请从管理页核对应用配置。")
		origin = ""
	}
	for _, setting := range originEnv(origin) {
		key, value, _ := strings.Cut(setting, "=")
		if err := os.Setenv(key, value); err != nil {
			return err
		}
	}
	l, err := bindGateway(socket, uid)
	if err != nil {
		return fmt.Errorf("无法初始化飞牛网关 Socket：%w", err)
	}
	defer l.Close()
	fd, err := l.File()
	if err != nil {
		return err
	}
	defer fd.Close()
	setup := panelIdentity(context.Background(), os.Args[0], "serve-fd", strconv.FormatUint(uint64(uid), 10), strconv.Itoa(int(port)))
	setup.ExtraFiles = []*os.File{fd}
	image := exec.Command("/usr/local/bin/gsm-container", "serve")
	if network == "tcp4" {
		// Go 的通用 TCP 监听会把 0.0.0.0 扩为双栈；显式前缀要求面板创建 IPv4 套接字。
		listen = "tcp4://" + listen
	}
	image.Env = append(os.Environ(), "GSM_PANEL_LISTEN="+listen)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(signals)
	results := make(chan error, 2)
	children := []*exec.Cmd{setup, image}
	for i, child := range children {
		child.Stdout, child.Stderr = os.Stdout, os.Stderr
		if err := child.Start(); err != nil {
			if i != 0 {
				_ = setup.Process.Signal(syscall.SIGTERM)
				<-results
			}
			return fmt.Errorf("无法启动 %s：%w", child.Path, err)
		}
		go func(cmd *exec.Cmd) { results <- cmd.Wait() }(child)
	}
	_ = fd.Close()
	remaining := len(children)
	var unexpected error
	select {
	case <-signals:
	case err := <-results:
		remaining--
		unexpected = fmt.Errorf("初始化网关或一体服务意外退出：%v", err)
	}
	for _, child := range children {
		_ = child.Process.Signal(syscall.SIGTERM)
	}
	for ; remaining > 0; remaining-- {
		<-results
	}
	return unexpected
}

func panelIdentity(ctx context.Context, binary string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, "/usr/bin/setpriv", append([]string{"--reuid=18600", "--regid=18600", "--clear-groups", "--no-new-privs", binary}, args...)...)
}

func checkPanelOrigin(ctx context.Context, origin string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, panelBin, "check-network")
	command.Env = append(os.Environ(), originEnv(origin)...)
	return command.Run()
}

func parsePort(value string) (uint16, error) {
	port, err := strconv.ParseUint(value, 10, 16)
	if err != nil || port < 1024 || port == 4941 {
		return 0, errors.New("飞牛面板端口无效")
	}
	return uint16(port), nil
}

func run() error {
	if len(os.Args) == 2 && os.Args[1] == "read-origin" {
		if os.Geteuid() != panelUser || os.Getegid() != panelUser {
			return errors.New("外部访问地址只能由容器面板账户读取")
		}
		origin, err := readOrigin(originFile)
		if err != nil {
			return err
		}
		if origin != "" {
			if err := checkPanelOrigin(context.Background(), origin); err != nil {
				return errors.New("当前镜像无法确认已保存的外部访问地址")
			}
		}
		_, err = fmt.Fprintln(os.Stdout, origin)
		return err
	}
	if len(os.Args) == 4 && os.Args[1] == "serve-fd" {
		uid, err := parseGatewayUID(os.Args[2])
		if err != nil {
			return err
		}
		port, err := parsePort(os.Args[3])
		if err != nil {
			return err
		}
		return serve(uid, port)
	}
	if len(os.Args) != 1 {
		return errors.New("飞牛容器入口不接受其他参数")
	}
	port, err := parsePort(os.Getenv("GSM_FNOS_PANEL_PORT"))
	if err != nil {
		return err
	}
	return launch(port)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "无法启动 GSManager 飞牛一体应用：", err)
		os.Exit(1)
	}
}
