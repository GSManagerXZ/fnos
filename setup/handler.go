package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"errors"
	"html/template"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const setupPath = "/app/GSManager/setup"
const openScriptPath = setupPath + "/open.js"

//go:embed web/open.js
var openScript string

type view struct {
	State, Message, Username, CSRF string
	PanelPort                      uint16
	PanelURL, SavedOrigin          string
	Success, OriginPending         bool
	OriginUnavailable              bool
	AdminsUnavailable              bool
	Admins                         []adminAccount
}

type adminAccount struct {
	ID       int64
	Username string
}

var errAdminMissing = errors.New("选中的超级管理账号不存在，请刷新页面后重试。")
var errResetUnknown = errors.New("未能确认密码是否已重置，请先用新密码尝试登录，不要直接重复提交。")

type maintenance struct {
	activeOrigin string
	originPath   string
	adminCommand func(context.Context, int64, string) ([]adminAccount, error)
	validate     func(context.Context, string) error
	audit        func(uint64, string, int64, string)
}

type notice struct {
	message string
	expires time.Time
}

type setupPage struct {
	page        *template.Template
	port        uint16
	ready       func() bool
	initialized func() (bool, error)
	activate    func(string, string) bool
	maintenance maintenance
	notices     map[uint64]notice
	mu          sync.Mutex
	csrfKey     [32]byte
}

func newSetupPage(page *template.Template, port uint16, ready func() bool, initialized func() (bool, error), activate func(string, string) bool, m maintenance) (*setupPage, error) {
	s := &setupPage{page: page, port: port, ready: ready, initialized: initialized, activate: activate, maintenance: m, notices: make(map[uint64]notice)}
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
		http.Error(w, "只有飞牛管理员可以在此管理 GSManager。", http.StatusForbidden)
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
	var action string
	if r.Method == http.MethodPost {
		kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		fetchSite := r.Header.Values("Sec-Fetch-Site")
		if (len(fetchSite) != 0 && (len(fetchSite) != 1 || fetchSite[0] != "same-origin")) || kind != "application/x-www-form-urlencoded" {
			http.Error(w, "请从飞牛应用入口打开管理页面后重试。", http.StatusForbidden)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "提交内容无效或超过大小限制。", http.StatusBadRequest)
			return
		}
		if csrf := r.PostForm["csrf"]; len(csrf) != 1 || subtle.ConstantTimeCompare([]byte(csrf[0]), []byte(s.token(uid))) != 1 {
			http.Error(w, "页面已失效，请重新打开飞牛管理入口。", http.StatusForbidden)
			return
		}
		action, _ = singleValue(r.PostForm, "action")
		if len(r.PostForm["action"]) > 1 || (action != "" && action != "initialize" && action != "reset-password" && action != "save-origin") {
			http.Error(w, "不支持此维护操作。", http.StatusBadRequest)
			return
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	already, err := s.initialized()
	if err != nil {
		s.show(w, http.StatusServiceUnavailable, view{State: "retry", Message: "无法核对面板就绪状态，未执行维护操作。"})
		return
	}
	if already {
		if r.Method == http.MethodPost && (action == "" || action == "initialize") {
			http.Redirect(w, r, setupPath, http.StatusSeeOther)
		} else if s.ready() {
			s.manage(w, r, uid, action)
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
	if action != "" && action != "initialize" {
		http.Error(w, "请先完成 GSManager 管理员初始化。", http.StatusConflict)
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

func singleValue(values url.Values, name string) (string, bool) {
	if v := values[name]; len(v) == 1 {
		return v[0], true
	}
	return "", false
}

func (s *setupPage) manage(w http.ResponseWriter, r *http.Request, uid uint64, action string) {
	m := s.maintenance
	saved, originErr := readOrigin(m.originPath)
	v := view{State: "ready", PanelPort: s.port, PanelURL: m.activeOrigin, CSRF: s.token(uid), SavedOrigin: saved,
		OriginPending: originErr == nil && saved != m.activeOrigin, OriginUnavailable: originErr != nil}
	code := http.StatusOK
	if r.Method == http.MethodPost {
		var message string
		if action == "save-origin" {
			code, message = m.saveOrigin(r, uid, saved, originErr)
		} else {
			code, message = m.resetPassword(r, uid)
		}
		if code == http.StatusOK {
			now := time.Now()
			for id, old := range s.notices {
				if now.After(old.expires) || len(s.notices) >= 64 {
					delete(s.notices, id)
				}
			}
			s.notices[uid] = notice{message, now.Add(time.Minute)}
			http.Redirect(w, r, setupPath, http.StatusSeeOther)
			return
		}
		v.Message = message
	} else if n, ok := s.notices[uid]; ok {
		delete(s.notices, uid)
		if time.Now().Before(n.expires) {
			v.Message, v.Success = n.message, true
		}
	}
	if m.adminCommand == nil {
		v.AdminsUnavailable = true
	} else {
		var err error
		v.Admins, err = m.adminCommand(r.Context(), 0, "")
		v.AdminsUnavailable = err != nil
	}
	s.show(w, code, v)
}

func (m maintenance) saveOrigin(r *http.Request, uid uint64, saved string, originErr error) (int, string) {
	if originErr != nil || m.validate == nil {
		return http.StatusServiceUnavailable, "无法读取现有访问地址，未覆盖原设置。请检查应用日志。"
	}
	origin, originOK := singleValue(r.PostForm, "origin")
	expected, expectedOK := singleValue(r.PostForm, "expectedOrigin")
	if !originOK || !expectedOK {
		return http.StatusBadRequest, "提交的访问地址无效，请刷新页面后重试。"
	}
	if expected != saved {
		return http.StatusConflict, "地址已被另一个页面修改，请核对当前设置后重试。"
	}
	canonical, err := normalizeOrigin(origin)
	if err != nil {
		return http.StatusBadRequest, err.Error()
	}
	if canonical == saved {
		return http.StatusOK, "外部访问地址未变化。"
	}
	if err := m.validate(r.Context(), canonical); err != nil {
		m.record(uid, "saveFnosPublicOrigin", 0, "failure")
		return http.StatusServiceUnavailable, "面板未能确认配置可用，未保存外部访问地址。请检查应用日志后重试。"
	}
	if err := writeOrigin(m.originPath, canonical); err != nil {
		m.record(uid, "saveFnosPublicOrigin", 0, "failure")
		return http.StatusServiceUnavailable, "无法保存外部访问地址，原设置未覆盖。请检查应用存储后重试。"
	}
	m.record(uid, "saveFnosPublicOrigin", 0, "success")
	return http.StatusOK, "外部访问地址已保存。"
}

func (m maintenance) resetPassword(r *http.Request, uid uint64) (int, string) {
	idText, idOK := singleValue(r.PostForm, "accountId")
	id, err := strconv.ParseInt(idText, 10, 64)
	if !idOK || err != nil || id <= 0 {
		return http.StatusBadRequest, "请选择要重置的超级管理账号。"
	}
	password, passOK := singleValue(r.PostForm, "password")
	confirm, confirmOK := singleValue(r.PostForm, "confirm")
	if !passOK || !confirmOK || !utf8.ValidString(password) || utf8.RuneCountInString(password) < 12 ||
		utf8.RuneCountInString(password) > 128 || len(password) > 512 || strings.ContainsFunc(password, func(r rune) bool {
		return r < 0x20 && r != '\t' || r == 0x7f
	}) {
		return http.StatusBadRequest, "新密码须为 12 到 128 个字符，不能包含换行等控制字符。"
	}
	if password != confirm {
		return http.StatusBadRequest, "两次输入的新密码不一致。"
	}
	if m.adminCommand == nil {
		return http.StatusServiceUnavailable, "面板密码重置入口不可用。"
	}
	if _, err := m.adminCommand(r.Context(), id, password); err != nil {
		outcome := "failure"
		if errors.Is(err, errResetUnknown) {
			outcome = "unknown"
		}
		m.record(uid, "resetFnosAdminPassword", id, outcome)
		if errors.Is(err, errAdminMissing) {
			return http.StatusConflict, err.Error()
		}
		if errors.Is(err, errResetUnknown) {
			return http.StatusServiceUnavailable, err.Error()
		}
		return http.StatusServiceUnavailable, "无法调用面板密码重置命令，未完成重置。请检查应用状态后重试。"
	}
	m.record(uid, "resetFnosAdminPassword", id, "success")
	return http.StatusOK, "管理员密码已重置，原浏览器会话已失效。"
}

func (m maintenance) record(uid uint64, operation string, id int64, outcome string) {
	if m.audit != nil {
		m.audit(uid, operation, id, outcome)
	}
}

func (s *setupPage) show(w http.ResponseWriter, code int, v view) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	_ = s.page.Execute(w, v)
}
