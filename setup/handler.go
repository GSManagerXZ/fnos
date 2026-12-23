package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"html/template"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

const setupPath = "/app/GSManager/setup"
const openScriptPath = setupPath + "/open.js"

//go:embed web/open.js
var openScript string

type view struct {
	State, Message, Username, CSRF string
	PanelPort                      uint16
}

type setupPage struct {
	page        *template.Template
	port        uint16
	ready       func() bool
	initialized func() (bool, error)
	activate    func(string, string) bool
	mu          sync.Mutex
	csrfKey     [32]byte
}

func newSetupPage(page *template.Template, port uint16, ready func() bool, initialized func() (bool, error), activate func(string, string) bool) (*setupPage, error) {
	s := &setupPage{page: page, port: port, ready: ready, initialized: initialized, activate: activate}
	if _, err := rand.Read(s.csrfKey[:]); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *setupPage) token(uid uint64) string {
	mac := hmac.New(sha256.New, s.csrfKey[:])
	_, _ = mac.Write([]byte(strconv.FormatUint(uid, 10)))
	return hex.EncodeToString(mac.Sum(nil))
}

func singleHeader(r *http.Request, name string) string {
	values := r.Header.Values(name)
	if len(values) != 1 {
		return ""
	}
	return values[0]
}

func (s *setupPage) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'unsafe-inline'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	if (r.URL.Path != setupPath && r.URL.Path != openScriptPath) || r.URL.ForceQuery || r.URL.RawQuery != "" || r.URL.RawPath != "" {
		http.NotFound(w, r)
		return
	}
	// 仅在已核对飞牛网关进程身份的 Unix 连接上使用网关用户字段。
	uid, err := strconv.ParseUint(singleHeader(r, "X-Trim-Userid"), 10, 32)
	if err != nil || uid == 0 || singleHeader(r, "X-Trim-Isadmin") != "true" {
		http.Error(w, "只有飞牛管理员可以初始化 GSManager。", http.StatusForbidden)
		return
	}
	if r.URL.Path == openScriptPath {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			http.Error(w, "不支持此请求方法。", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		_, _ = w.Write([]byte(openScript))
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "不支持此请求方法。", http.StatusMethodNotAllowed)
		return
	}
	if r.Method == http.MethodPost {
		kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		fetchSite := r.Header.Values("Sec-Fetch-Site")
		if (len(fetchSite) != 0 && (len(fetchSite) != 1 || fetchSite[0] != "same-origin")) || kind != "application/x-www-form-urlencoded" {
			http.Error(w, "请从飞牛应用入口打开初始化页面后重试。", http.StatusForbidden)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "提交内容无效或超过大小限制。", http.StatusBadRequest)
			return
		}
		if csrf := r.PostForm["csrf"]; len(csrf) != 1 || subtle.ConstantTimeCompare([]byte(csrf[0]), []byte(s.token(uid))) != 1 {
			http.Error(w, "页面已失效，请重新打开初始化入口。", http.StatusForbidden)
			return
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	already, err := s.initialized()
	if err != nil {
		http.Error(w, "无法核对面板初始化状态，未写入账号。", http.StatusServiceUnavailable)
		return
	}
	if already {
		if r.Method == http.MethodPost {
			http.Redirect(w, r, setupPath, http.StatusSeeOther)
		} else if s.ready() {
			s.show(w, http.StatusOK, view{State: "ready", PanelPort: s.port})
		} else {
			s.show(w, http.StatusOK, view{State: "retry"})
		}
		return
	}
	v := view{State: "setup", CSRF: s.token(uid)}
	if r.Method == http.MethodGet {
		s.show(w, http.StatusOK, v)
		return
	}
	name, pass, confirm := r.PostForm["username"], r.PostForm["password"], r.PostForm["confirm"]
	if len(name) != 1 || len(pass) != 1 || len(confirm) != 1 || strings.ContainsAny(name[0]+pass[0], "\r\n\x00") {
		http.Error(w, "账号或密码格式不正确。", http.StatusBadRequest)
		return
	}
	v.Username = strings.TrimSpace(name[0])
	if n := utf8.RuneCountInString(v.Username); !utf8.ValidString(v.Username) || n == 0 || n > 64 {
		v.Username, v.Message = "", "请输入 1 到 64 个字符的管理员账号。"
	} else if n := utf8.RuneCountInString(pass[0]); !utf8.ValidString(pass[0]) || n < 12 || n > 128 || len(pass[0]) > 512 {
		v.Message = "密码须为 12 到 128 个字符。"
	} else if pass[0] != confirm[0] {
		v.Message = "两次输入的密码不一致。"
	}
	if v.Message != "" {
		s.show(w, http.StatusBadRequest, v)
		return
	}
	if !s.activate(v.Username, pass[0]) {
		v.Message = "无法创建管理员，请检查本应用状态后重试。"
		s.show(w, http.StatusServiceUnavailable, v)
		return
	}
	// 不响应提交正文；重载只发起 GET，不能重复提交密码。
	http.Redirect(w, r, setupPath, http.StatusSeeOther)
}

func (s *setupPage) show(w http.ResponseWriter, code int, v view) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	_ = s.page.Execute(w, v)
}
