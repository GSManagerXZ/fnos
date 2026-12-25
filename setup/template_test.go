package main_test

import (
	"bytes"
	"html"
	"html/template"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

type adminAccount struct {
	ID       int64
	Username string
}

type pageData struct {
	State             string
	Message           string
	Success           bool
	Username          string
	CSRF              string
	PanelPort         uint16
	PanelURL          string
	SavedOrigin       string
	OriginPending     bool
	OriginUnavailable bool
	AdminsUnavailable bool
	Admins            []adminAccount
}

type tag struct {
	name  string
	attrs map[string]string
}

var (
	tagPattern    = regexp.MustCompile(`(?s)<([a-zA-Z][a-zA-Z0-9-]*)(\s[^<>]*)?>`)
	attrPattern   = regexp.MustCompile(`([a-zA-Z_:][a-zA-Z0-9_:.-]*)(?:\s*=\s*"([^"]*)")?`)
	scriptPattern = regexp.MustCompile(`(?s)<script\b([^>]*)>(.*?)</script>`)
	formPattern   = regexp.MustCompile(`(?s)<form\b([^>]*)>(.*?)</form>`)
	optionPattern = regexp.MustCompile(`(?s)<option\b([^>]*)>(.*?)</option>`)
	anchorPattern = regexp.MustCompile(`(?s)<a\b([^>]*)>(.*?)</a>`)
	noticePattern = regexp.MustCompile(`(?s)<p class="notice([^"]*)" role="(alert|status)">(.*?)</p>`)
	tagStrip      = regexp.MustCompile(`<[^>]*>`)
)

func templateSource(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位测试文件路径")
	}
	src, err := os.ReadFile(filepath.Join(filepath.Dir(file), "web", "setup.html"))
	if err != nil {
		t.Fatalf("读取模板失败: %v", err)
	}
	return string(src)
}

func renderPage(t *testing.T, data any) string {
	t.Helper()
	tmpl, err := template.New("setup.html").Parse(templateSource(t))
	if err != nil {
		t.Fatalf("解析模板失败: %v", err)
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		t.Fatalf("执行模板失败: %v", err)
	}
	return buf.String()
}

func parseAttrs(raw string) map[string]string {
	attrs := map[string]string{}
	for _, match := range attrPattern.FindAllStringSubmatch(raw, -1) {
		attrs[strings.ToLower(match[1])] = html.UnescapeString(match[2])
	}
	return attrs
}

func parseTags(fragment string) []tag {
	var tags []tag
	for _, match := range tagPattern.FindAllStringSubmatch(fragment, -1) {
		tags = append(tags, tag{name: strings.ToLower(match[1]), attrs: parseAttrs(match[2])})
	}
	return tags
}

func formFragment(t *testing.T, doc string) (map[string]string, string) {
	t.Helper()
	match := regexp.MustCompile(`(?s)<form\b([^>]*)>(.*?)</form>`).FindStringSubmatch(doc)
	if match == nil {
		t.Fatal("设置页缺少表单")
	}
	return parseAttrs(match[1]), match[2]
}

func inputByName(t *testing.T, tags []tag, name string) tag {
	t.Helper()
	for _, candidate := range tags {
		if candidate.name == "input" && candidate.attrs["name"] == name {
			return candidate
		}
	}
	t.Fatalf("缺少名为 %q 的输入框", name)
	return tag{}
}

func noticeText(t *testing.T, doc string) (string, bool) {
	t.Helper()
	text, _, _, ok := noticeOf(doc)
	return text, ok
}

func noticeOf(doc string) (text, extraClass, role string, ok bool) {
	match := noticePattern.FindStringSubmatch(doc)
	if match == nil {
		return "", "", "", false
	}
	return html.UnescapeString(match[3]), match[1], match[2], true
}

func findForm(doc, action string) (map[string]string, string, bool) {
	for _, match := range formPattern.FindAllStringSubmatch(doc, -1) {
		attrs, inner := parseAttrs(match[1]), match[2]
		for _, tg := range parseTags(inner) {
			if tg.name == "input" && tg.attrs["type"] == "hidden" && tg.attrs["name"] == "action" && tg.attrs["value"] == action {
				return attrs, inner, true
			}
		}
	}
	return nil, "", false
}

func formByAction(t *testing.T, doc, action string) (map[string]string, string) {
	t.Helper()
	attrs, inner, ok := findForm(doc, action)
	if !ok {
		t.Fatalf("缺少 action=%q 的表单", action)
	}
	return attrs, inner
}

func controlNames(tags []tag) string {
	var names []string
	for _, tg := range tags {
		if tg.name == "input" || tg.name == "select" {
			names = append(names, tg.attrs["name"])
		}
	}
	return strings.Join(names, ",")
}

func anchorByID(t *testing.T, doc, id string) (map[string]string, string) {
	t.Helper()
	for _, match := range anchorPattern.FindAllStringSubmatch(doc, -1) {
		if attrs := parseAttrs(match[1]); attrs["id"] == id {
			return attrs, strings.TrimSpace(html.UnescapeString(tagStrip.ReplaceAllString(match[2], "")))
		}
	}
	t.Fatalf("缺少 id=%q 的链接", id)
	return nil, ""
}

func paragraphByID(t *testing.T, doc, id string) string {
	t.Helper()
	match := regexp.MustCompile(`(?s)<p\b[^>]*\bid="` + regexp.QuoteMeta(id) + `"[^>]*>(.*?)</p>`).FindStringSubmatch(doc)
	if match == nil {
		t.Fatalf("缺少 id=%q 的段落", id)
	}
	return strings.TrimSpace(html.UnescapeString(tagStrip.ReplaceAllString(match[1], "")))
}

func buttonTexts(doc string) []string {
	var texts []string
	for _, match := range regexp.MustCompile(`(?s)<button\b[^>]*>(.*?)</button>`).FindAllStringSubmatch(doc, -1) {
		texts = append(texts, strings.TrimSpace(html.UnescapeString(tagStrip.ReplaceAllString(match[1], ""))))
	}
	return texts
}

func assertContainsAll(t *testing.T, doc string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(doc, want) {
			t.Errorf("页面缺少必需文案 %q", want)
		}
	}
}

func assertNoActiveControls(t *testing.T, doc string) {
	t.Helper()
	for _, banned := range []string{"<form", "<input", "<select", "<button", "type=\"password\"", "name=\"csrf\""} {
		if strings.Contains(doc, banned) {
			t.Errorf("此状态不应出现 %q", banned)
		}
	}
	for _, tg := range parseTags(doc) {
		if tg.name == "form" || tg.name == "input" || tg.name == "select" || tg.name == "button" {
			t.Errorf("此状态不应出现可提交控件 <%s>", tg.name)
		}
	}
}

func assertNoRedirectScript(t *testing.T, doc string) {
	t.Helper()
	if scriptPattern.MatchString(doc) || strings.Contains(strings.ToLower(doc), "<script") ||
		regexp.MustCompile(`(?i)\b(src|href)\s*=`).MatchString(doc) {
		t.Error("此状态不应加载脚本或引用外部资源")
	}
	for _, banned := range []string{"open.js", "data-panel-port"} {
		if strings.Contains(doc, banned) {
			t.Errorf("此状态不应出现 %q", banned)
		}
	}
}

func TestTemplateIsStaticAndSelfContained(t *testing.T) {
	src := templateSource(t)
	doc := renderPage(t, pageData{State: "setup", CSRF: "csrf-token", PanelPort: 42080})

	if !strings.HasPrefix(doc, "<!doctype html>") {
		t.Fatal("渲染结果必须以 <!doctype html> 开头")
	}
	for name, check := range map[string]string{
		"模板源": src,
		"渲染页": doc,
	} {
		for _, pattern := range []string{
			`(?i)<link\b`,
			`(?i)<img\b`,
			`(?i)<iframe\b`,
			`(?i)<object\b`,
			`(?i)<embed\b`,
			`(?i)<base\b`,
			`(?i)\s(on[a-z]+|srcdoc)\s*=`,
			`(?i)javascript:`,
			`(?i)url\s*\(`,
			`(?i)@import`,
			`(?i)@font-face`,
			`(?i)<meta[^>]+http-equiv`,
		} {
			if regexp.MustCompile(pattern).MatchString(check) {
				t.Errorf("%s 命中禁止模式 %q（必须无外链、无外部资源）", name, pattern)
			}
		}
	}
	if regexp.MustCompile(`(?i)(href|src)\s*=\s*"https?://`).MatchString(src) {
		t.Error("模板源不应写死外部 href/src（示例地址只作为提示文字）")
	}
	assertNoRedirectScript(t, doc)
	if strings.Contains(doc, "42080") {
		t.Error("首次设置页不应输出面板端口")
	}

	if strings.Count(doc, `action="/app/GSManager/setup"`) != 1 {
		t.Error("表单必须且只能提交到 /app/GSManager/setup 一次")
	}
	if !strings.Contains(doc, `<html lang="zh-CN">`) {
		t.Error("页面语言必须为 zh-CN")
	}
	viewport := regexp.MustCompile(`<meta name="viewport" content="([^"]*)">`).FindStringSubmatch(doc)
	if viewport == nil || !strings.Contains(viewport[1], "width=device-width") || !strings.Contains(viewport[1], "initial-scale=1") {
		t.Error("viewport 必须支持响应式宽度与正常缩放")
	}
	if viewport != nil && (strings.Contains(viewport[1], "maximum-scale") || strings.Contains(viewport[1], "user-scalable=no")) {
		t.Error("viewport 不得禁止用户缩放")
	}
	if !strings.Contains(doc, `<meta charset="utf-8">`) {
		t.Error("页面必须声明 UTF-8")
	}
	if strings.Contains(doc, "{{") || strings.Contains(doc, "ZgotmplZ") {
		t.Error("合法数据渲染后不应残留模板动作或转义失败标记")
	}
}

func TestSetupStateMatchesFormContract(t *testing.T) {
	csrf := "csrf-<&>\"'"
	doc := renderPage(t, pageData{State: "setup", CSRF: csrf})
	formAttrs, inner := formFragment(t, doc)

	if formAttrs["method"] != "post" {
		t.Errorf("表单 method 应为 post，实际为 %q", formAttrs["method"])
	}
	if formAttrs["action"] != "/app/GSManager/setup" {
		t.Errorf("表单 action 应为 /app/GSManager/setup，实际为 %q", formAttrs["action"])
	}
	if _, exists := formAttrs["novalidate"]; exists {
		t.Error("表单应保留原生校验，不应设置 novalidate")
	}

	tags := parseTags(inner)
	var names []string
	for _, tg := range tags {
		if tg.name == "input" {
			names = append(names, tg.attrs["name"])
		}
	}
	if got := strings.Join(names, ","); got != "csrf,action,username,password,confirm" {
		t.Errorf("表单字段顺序或名称不符，实际为 %s", got)
	}

	csrfInput := inputByName(t, tags, "csrf")
	if csrfInput.attrs["type"] != "hidden" {
		t.Errorf("csrf 必须是 hidden，实际为 %q", csrfInput.attrs["type"])
	}
	if csrfInput.attrs["value"] != csrf {
		t.Errorf("csrf 值转义后应还原为原值，实际为 %q", csrfInput.attrs["value"])
	}
	actionInput := inputByName(t, tags, "action")
	if actionInput.attrs["type"] != "hidden" || actionInput.attrs["value"] != "initialize" {
		t.Errorf("首次设置必须提交 hidden action=initialize，实际为 %v", actionInput.attrs)
	}

	username := inputByName(t, tags, "username")
	if username.attrs["type"] != "text" || username.attrs["autocomplete"] != "username" {
		t.Errorf("用户名输入框的 type/autocomplete 不正确: %v", username.attrs)
	}
	for _, attr := range []string{"required"} {
		if _, ok := username.attrs[attr]; !ok {
			t.Errorf("用户名输入框缺少 %s", attr)
		}
	}
	if username.attrs["spellcheck"] != "false" || username.attrs["autocapitalize"] != "none" || username.attrs["autocorrect"] != "off" {
		t.Errorf("用户名输入框应关闭拼写与首字母自动处理: %v", username.attrs)
	}
	if _, hasValue := username.attrs["value"]; hasValue {
		t.Error("没有失败输入时用户名不应带 value 属性")
	}

	for _, name := range []string{"password", "confirm"} {
		field := inputByName(t, tags, name)
		if field.attrs["type"] != "password" {
			t.Errorf("%s 必须为 password 类型", name)
		}
		if field.attrs["autocomplete"] != "new-password" {
			t.Errorf("%s 的 autocomplete 应为 new-password，实际为 %q", name, field.attrs["autocomplete"])
		}
		if _, ok := field.attrs["required"]; !ok {
			t.Errorf("%s 应设置 required", name)
		}
		if _, hasValue := field.attrs["value"]; hasValue {
			t.Errorf("%s 绝不能输出 value", name)
		}
		if _, hasPlaceholder := field.attrs["placeholder"]; hasPlaceholder {
			t.Errorf("%s 不应使用占位文本代替标签", name)
		}
	}

	password := inputByName(t, tags, "password")
	hintID := password.attrs["aria-describedby"]
	if hintID != "password-hint" {
		t.Errorf("密码提示应通过 aria-describedby 关联，实际为 %q", hintID)
	}
	var hint string
	labelText := map[string]string{}
	var ids []string
	for _, match := range regexp.MustCompile(`(?s)<(p|label)\b([^>]*)>(.*?)</(?:p|label)>`).FindAllStringSubmatch(inner, -1) {
		attrs, text := parseAttrs(match[2]), strings.TrimSpace(html.UnescapeString(match[3]))
		if attrs["id"] == hintID {
			hint = text
		}
		if match[1] == "label" && attrs["for"] != "" {
			labelText[attrs["for"]] = text
		}
	}
	if hint == "" {
		t.Error("密码提示文本缺失或为空")
	}
	for _, tg := range tags {
		if tg.name == "input" && tg.attrs["id"] != "" {
			ids = append(ids, tg.attrs["id"])
			label, ok := labelText[tg.attrs["id"]]
			if !ok || label == "" {
				t.Errorf("输入框 %q 缺少可点击标签", tg.attrs["id"])
			}
		}
	}
	if got := strings.Join(ids, ","); got != "username,password,confirm" {
		t.Errorf("可见输入框 id 不符合预期: %s", got)
	}

	var submit tag
	for _, tg := range tags {
		if tg.name == "button" {
			submit = tg
		}
	}
	if submit.name != "button" || submit.attrs["type"] != "submit" {
		t.Error("表单缺少原生 submit 按钮")
	}
	buttonText := regexp.MustCompile(`(?s)<button\b[^>]*>(.*?)</button>`).FindStringSubmatch(inner)
	if buttonText == nil || strings.TrimSpace(buttonText[1]) != "创建管理员账号" {
		t.Error("提交按钮文案应为「创建管理员账号」")
	}

	allTags := parseTags(doc)
	seen := map[string]int{}
	for _, tg := range allTags {
		if _, ok := tg.attrs["autofocus"]; ok {
			t.Error("页面不应强制 autofocus")
		}
		if id := tg.attrs["id"]; id != "" {
			seen[id]++
			if seen[id] > 1 {
				t.Errorf("id %q 重复", id)
			}
		}
	}
	if !strings.Contains(doc, `id="username"`) || !strings.Contains(doc, `for="username"`) {
		t.Error("用户名输入框的标签关联缺失")
	}
	if strings.Contains(doc, `role="alert"`) {
		t.Error("没有反馈消息时不应输出提示区")
	}
	if _, shown := noticeText(t, doc); shown {
		t.Error("空 Message 不应渲染提示区")
	}
	for _, want := range []string{"不会自动打开面板", "「进入面板」"} {
		if !strings.Contains(doc, want) {
			t.Errorf("首次设置页应交代后续流程 %q", want)
		}
	}
	if strings.Contains(doc, "将自动在同一标签页进入") {
		t.Error("首次设置页不应再承诺自动进入")
	}
}

func TestSetupRestoresOnlyPreviousUsername(t *testing.T) {
	username := `old"user'<&>`
	doc := renderPage(t, pageData{State: "setup", Username: username, CSRF: "token"})
	_, inner := formFragment(t, doc)
	tags := parseTags(inner)

	field := inputByName(t, tags, "username")
	if field.attrs["value"] != username {
		t.Errorf("用户名应回填为 %q，实际为 %q", username, field.attrs["value"])
	}
	for _, name := range []string{"password", "confirm"} {
		if _, hasValue := inputByName(t, tags, name).attrs["value"]; hasValue {
			t.Errorf("%s 不得因失败回显任何值", name)
		}
	}
}

func TestFeedbackUsernameAndCSRFAreEscaped(t *testing.T) {
	message := `<img src=x onerror="alert('m')"> & "反馈" <script>alert(1)</script>`
	username := `" autofocus onfocus="alert(1)"><script>alert(2)</script>`
	csrf := `c" onfocus="alert(3)&<>'`
	doc := renderPage(t, pageData{State: "setup", Message: message, Username: username, CSRF: csrf})

	gotNotice, shown := noticeText(t, doc)
	if !shown {
		t.Fatal("有 Message 时应渲染提示区")
	}
	if gotNotice != message {
		t.Errorf("提示文本应转义后完整还原，实际为 %q", gotNotice)
	}
	for _, raw := range []string{"<script>alert", "<img src=x", " onfocus=\"alert", " onerror=\"alert"} {
		if strings.Contains(doc, raw) {
			t.Errorf("渲染结果包含未转义片段 %q", raw)
		}
	}

	for _, tg := range parseTags(doc) {
		for name := range tg.attrs {
			if strings.HasPrefix(name, "on") || name == "autofocus" {
				t.Errorf("消息或用户名注入出了额外属性 %q", name)
			}
		}
	}
	_, inner := formFragment(t, doc)
	tags := parseTags(inner)
	if got := inputByName(t, tags, "username").attrs["value"]; got != username {
		t.Errorf("用户名值应转义并完整还原为 %q，实际为 %q", username, got)
	}
	if got := inputByName(t, tags, "csrf").attrs["value"]; got != csrf {
		t.Errorf("CSRF 值应转义并完整还原为 %q，实际为 %q", csrf, got)
	}
}

func TestRetryStateHasNoFormOrSecrets(t *testing.T) {
	message := `后端反馈：<b>未能启动</b>`
	doc := renderPage(t, pageData{
		State:         "retry",
		Message:       message,
		Username:      "leftover-user-must-not-render",
		CSRF:          "secret-csrf-must-not-render",
		PanelPort:     42080,
		PanelURL:      "https://leak-panel.example.com",
		SavedOrigin:   "https://leak-saved.example.com",
		OriginPending: true,
		Admins:        []adminAccount{{ID: 9, Username: "leak-admin-must-not-render"}},
	})
	for _, want := range []string{"面板尚未就绪", "如果已经创建管理员，无需再次设置", "返回飞牛应用中心", "停用后重新启用", "飞牛桌面", "「进入面板」"} {
		if !strings.Contains(doc, want) {
			t.Errorf("未就绪提示缺少 %q", want)
		}
	}
	for _, unwanted := range []string{
		"leftover-user-must-not-render", "secret-csrf-must-not-render", "<b>未能启动</b>", "42080",
		"leak-panel.example.com", "leak-saved.example.com", "leak-admin-must-not-render",
		"创建管理员账号", "管理员账号已经创建并保存", "正在同一标签页进入", "自动进入原版管理网页", "配置端口",
	} {
		if strings.Contains(doc, unwanted) {
			t.Errorf("retry 状态不应输出 %q", unwanted)
		}
	}
	assertNoActiveControls(t, doc)
	assertNoRedirectScript(t, doc)
	gotNotice, shown := noticeText(t, doc)
	if !shown || gotNotice != message {
		t.Errorf("可选反馈应转义展示，实际为 %q（存在=%v）", gotNotice, shown)
	}
	if len(regexp.MustCompile(`<h1\b`).FindAllString(doc, -1)) != 1 {
		t.Error("retry 页应恰有一个 h1")
	}
}

func TestUnknownStateNeverRendersForm(t *testing.T) {
	for _, state := range []string{"", "SETUP", "ready ", "other", "<script>"} {
		doc := renderPage(t, pageData{
			State:         state,
			Message:       "无法确认当前状态",
			Username:      "leftover-user",
			CSRF:          "secret-csrf",
			PanelPort:     42080,
			PanelURL:      "https://leak-panel.example.com",
			SavedOrigin:   "https://leak-saved.example.com",
			OriginPending: true,
			Admins:        []adminAccount{{ID: 9, Username: "leak-admin"}},
		})
		assertNoActiveControls(t, doc)
		assertNoRedirectScript(t, doc)
		assertContainsAll(t, doc, "设置状态暂不可用", "重新打开 GSManager 4 的首次设置入口")
		for _, leak := range []string{"leftover-user", "secret-csrf", "42080", "leak-panel.example.com", "leak-saved.example.com", "leak-admin"} {
			if strings.Contains(doc, leak) {
				t.Errorf("未知状态 %q 不应输出 %q", state, leak)
			}
		}
		if got, shown := noticeText(t, doc); !shown || got != "无法确认当前状态" {
			t.Errorf("未知状态 %q 有 Message 时应转义展示", state)
		}
	}
}

func TestAllStatesKeepSemanticStructure(t *testing.T) {
	for _, state := range []string{"setup", "ready", "retry"} {
		t.Run(state, func(t *testing.T) {
			doc := renderPage(t, pageData{State: state, CSRF: "token", Username: "tester", Message: "公共反馈", PanelPort: 42080,
				SavedOrigin: "https://saved.example.com", Admins: []adminAccount{{ID: 1, Username: "root"}}})
			if strings.Count(doc, "<main") != 1 || strings.Count(doc, "</main>") != 1 {
				t.Error("页面应恰有一个 main 地标")
			}
			if strings.Count(doc, "<h1") != 1 || strings.Count(doc, "</h1>") != 1 {
				t.Error("页面应恰有一个一级标题")
			}
			h1At, h2At := strings.Index(doc, "<h1"), strings.Index(doc, "<h2")
			if h1At < 0 || (h2At >= 0 && h2At < h1At) {
				t.Error("标题层级必须从 h1 开始")
			}
			if strings.Count(doc, `id="page-title"`) != 1 {
				t.Error("面板应以唯一的 page-title 作为无障碍名称")
			}
			docText := html.UnescapeString(regexp.MustCompile(`(?s)<body>(.*)</body>`).FindStringSubmatch(doc)[1])
			for _, tg := range parseTags(regexp.MustCompile(`(?s)<main.*?</main>`).FindStringSubmatch(doc)[0]) {
				if name, ok := tg.attrs["type"]; ok && name == "submit" && tg.name != "button" {
					t.Error("提交控件必须是原生 button")
				}
			}
			if !strings.Contains(docText, "飞牛") || !strings.Contains(docText, "GSManager 4") {
				t.Error("页面文案应明确指向飞牛与 GSManager 4")
			}
		})
	}
}

func TestReadyEntryUsesEffectiveOrigin(t *testing.T) {
	admins := []adminAccount{{ID: 1, Username: "root"}}
	for _, tc := range []struct {
		name        string
		panelURL    string
		wantHref    string
		wantDefault bool
	}{
		{"default", "", "#enter-panel", true},
		{"custom", "https://panel.example.com:8443", "https://panel.example.com:8443", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := renderPage(t, pageData{State: "ready", CSRF: "csrf-ready", PanelPort: 42080, PanelURL: tc.panelURL, SavedOrigin: tc.panelURL, Admins: admins})
			anchor, text := anchorByID(t, doc, "enter-panel")
			if text != "进入面板" {
				t.Errorf("入口按钮文案应为「进入面板」，实际为 %q", text)
			}
			if anchor["href"] != tc.wantHref {
				t.Errorf("入口 href 应为 %q，实际为 %q", tc.wantHref, anchor["href"])
			}
			_, isDefault := anchor["data-panel-default"]
			if isDefault != tc.wantDefault {
				t.Errorf("默认链接标记应为 %v，实际 %v", tc.wantDefault, isDefault)
			}
			if strings.Contains(anchor["href"], "42080") {
				t.Error("服务端不应把端口写进入口 href")
			}
			hint := paragraphByID(t, doc, "enter-hint")
			if tc.wantDefault {
				if !strings.Contains(hint, "42080") || !strings.Contains(hint, "当前飞牛 NAS 地址") || !strings.Contains(hint, "手动打开") {
					t.Errorf("默认入口应提供端口和手动打开提示，实际 %q", hint)
				}
			} else if !strings.Contains(hint, tc.panelURL) {
				t.Errorf("外部入口应展示当前生效地址，实际 %q", hint)
			}
			scripts := scriptPattern.FindAllStringSubmatch(doc, -1)
			if len(scripts) != 1 || strings.TrimSpace(scripts[0][2]) != "" {
				t.Fatalf("ready 页应恰有一个无内联代码的外置脚本，实际 %d 个", len(scripts))
			}
			attrs := parseAttrs(scripts[0][1])
			if attrs["src"] != "/app/GSManager/setup/open.js" || attrs["data-panel-port"] != "42080" {
				t.Errorf("ready 脚本属性不符: %v", attrs)
			}
			if _, ok := attrs["defer"]; !ok {
				t.Error("ready 脚本应使用 defer")
			}
			var refs []string
			for _, tg := range parseTags(doc) {
				if v, ok := tg.attrs["href"]; ok {
					refs = append(refs, tg.name+" href="+v)
				}
				if v, ok := tg.attrs["src"]; ok {
					refs = append(refs, tg.name+" src="+v)
				}
			}
			if got := strings.Join(refs, "|"); got != "a href="+tc.wantHref+"|script src=/app/GSManager/setup/open.js" {
				t.Errorf("页面只应有入口链接与同源脚本引用，实际 %v", refs)
			}
			if regexp.MustCompile(`(?i)<meta[^>]+http-equiv|(?i)\son[a-z]+\s*=`).MatchString(doc) {
				t.Error("页面不得包含自动刷新或内联事件")
			}
		})
	}
}

func TestReadyEntryEscapesPanelURL(t *testing.T) {
	for _, tc := range []struct{ name, panelURL, wantPrefix string }{
		{"脚本协议", "javascript:alert(1)", "#ZgotmplZ"},
		{"属性注入", `https://panel.example.com/" onclick="alert(1)`, "https://panel.example.com/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := renderPage(t, pageData{State: "ready", PanelPort: 42080, PanelURL: tc.panelURL})
			anchor, _ := anchorByID(t, doc, "enter-panel")
			if !strings.HasPrefix(anchor["href"], tc.wantPrefix) || strings.HasPrefix(strings.ToLower(anchor["href"]), "javascript:") {
				t.Errorf("PanelURL 必须经模板安全转义，实际 href=%q", anchor["href"])
			}
			if _, injected := anchor["onclick"]; injected {
				t.Error("PanelURL 不得注入事件属性")
			}
			if n := len(scriptPattern.FindAllString(doc, -1)); n != 1 {
				t.Errorf("PanelURL 不得注入第二个脚本，实际 %d 个", n)
			}
		})
	}
}

func TestReadyMaintenanceForms(t *testing.T) {
	csrf := `csrf" <&>`
	admins := []adminAccount{{ID: 7, Username: "root"}, {ID: 42, Username: `admin"<&>`}}
	doc := renderPage(t, pageData{State: "ready", CSRF: csrf, PanelPort: 42080, PanelURL: "https://old.example.com", SavedOrigin: "https://new.example.com", OriginPending: true, Admins: admins})

	resetAttrs, resetInner := formByAction(t, doc, "reset-password")
	if resetAttrs["method"] != "post" || resetAttrs["action"] != "/app/GSManager/setup" {
		t.Errorf("重置表单 method/action 不符: %v", resetAttrs)
	}
	resetTags := parseTags(resetInner)
	if got := controlNames(resetTags); got != "csrf,action,accountId,password,confirm" {
		t.Errorf("重置表单控件顺序不符: %s", got)
	}
	if in := inputByName(t, resetTags, "csrf"); in.attrs["type"] != "hidden" || in.attrs["value"] != csrf {
		t.Errorf("重置表单 CSRF 不符: %v", in.attrs)
	}
	if in := inputByName(t, resetTags, "action"); in.attrs["value"] != "reset-password" || in.attrs["type"] != "hidden" {
		t.Errorf("重置表单 action 不符: %v", in.attrs)
	}
	var selectTag tag
	for _, tg := range resetTags {
		if tg.name == "select" {
			selectTag = tg
		}
	}
	if selectTag.attrs["name"] != "accountId" || selectTag.attrs["id"] != "reset-account" {
		t.Errorf("账号选择框不符合 accountId 契约: %v", selectTag.attrs)
	}
	if _, ok := selectTag.attrs["required"]; !ok {
		t.Error("账号选择框应 required")
	}
	selectMatch := regexp.MustCompile(`(?s)<select\b[^>]*>(.*?)</select>`).FindStringSubmatch(resetInner)
	if selectMatch == nil {
		t.Fatal("缺少账号 select")
	}
	options := optionPattern.FindAllStringSubmatch(selectMatch[1], -1)
	if len(options) != len(admins)+1 {
		t.Fatalf("账号选项计数不符: %d", len(options))
	}
	placeholder := parseAttrs(options[0][1])
	if placeholder["value"] != "" || strings.TrimSpace(options[0][2]) != "请选择账号" {
		t.Errorf("首项应为占位项: %v %q", placeholder, options[0][2])
	}
	if _, ok := placeholder["disabled"]; !ok {
		t.Error("占位项应 disabled")
	}
	for i, admin := range admins {
		attrs := parseAttrs(options[i+1][1])
		if attrs["value"] != strconv.FormatInt(admin.ID, 10) || strings.TrimSpace(html.UnescapeString(options[i+1][2])) != admin.Username {
			t.Errorf("账号选项 %d 不符: %v %q", i, attrs, options[i+1][2])
		}
	}
	for _, name := range []string{"password", "confirm"} {
		field := inputByName(t, resetTags, name)
		if field.attrs["type"] != "password" || field.attrs["autocomplete"] != "new-password" {
			t.Errorf("重置密码字段 %s 属性不符: %v", name, field.attrs)
		}
		if _, ok := field.attrs["required"]; !ok {
			t.Errorf("重置密码字段 %s 应 required", name)
		}
		if _, hasValue := field.attrs["value"]; hasValue {
			t.Errorf("重置密码字段 %s 不得回显 value", name)
		}
	}
	if got := buttonTexts(resetInner); len(got) != 1 || got[0] != "重置密码" {
		t.Errorf("重置按钮文案不符: %v", got)
	}
	if strings.Contains(doc, `admin"<&>`) || strings.Contains(doc, `csrf" <&>`) {
		t.Error("账号名或 CSRF 未转义")
	}
	for _, want := range []string{"会话会失效", "面板不会重启", "选择要重置的超级管理员账号"} {
		if !strings.Contains(doc, want) {
			t.Errorf("重置区域缺少提示 %q", want)
		}
	}

	originAttrs, originInner := formByAction(t, doc, "save-origin")
	if originAttrs["method"] != "post" || originAttrs["action"] != "/app/GSManager/setup" {
		t.Errorf("保存地址表单 method/action 不符: %v", originAttrs)
	}
	originTags := parseTags(originInner)
	if got := controlNames(originTags); got != "csrf,action,expectedOrigin,origin" {
		t.Errorf("保存地址表单控件顺序不符: %s", got)
	}
	for name, want := range map[string]string{"csrf": csrf, "action": "save-origin", "expectedOrigin": "https://new.example.com"} {
		if in := inputByName(t, originTags, name); in.attrs["type"] != "hidden" || in.attrs["value"] != want {
			t.Errorf("保存地址表单 %s 不符: %v", name, in.attrs)
		}
	}
	origin := inputByName(t, originTags, "origin")
	if origin.attrs["type"] != "url" || origin.attrs["value"] != "https://new.example.com" || origin.attrs["id"] != "origin" {
		t.Errorf("origin 输入框不符: %v", origin.attrs)
	}
	if _, required := origin.attrs["required"]; required {
		t.Error("origin 应允许留空以恢复默认")
	}
	if got := buttonTexts(originInner); len(got) != 1 || got[0] != "保存外部访问地址" {
		t.Errorf("保存地址按钮文案不符: %v", got)
	}
	for _, want := range []string{
		"不改变监听端口", "不要包含路径或查询参数", "HTTPS", "留空保存可恢复本地默认地址",
		"不会自动重启面板", "先安排停服", "停用并重新启用 GSManager 4",
		"已保存的更改将在重启 GSManager 4 后生效", "仍使用已生效的地址",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("外部地址区域缺少提示 %q", want)
		}
	}
	if anchor, _ := anchorByID(t, doc, "enter-panel"); anchor["href"] != "https://old.example.com" {
		t.Errorf("待生效期间入口应指向已生效地址，实际 %q", anchor["href"])
	}

	saved := `https://panel.example.com/" autofocus onfocus="alert(1)"><script>alert(2)</script>`
	escapedDoc := renderPage(t, pageData{State: "ready", CSRF: csrf, PanelPort: 42080, SavedOrigin: saved, Admins: admins})
	_, escapedInner := formByAction(t, escapedDoc, "save-origin")
	escapedTags := parseTags(escapedInner)
	if got := inputByName(t, escapedTags, "origin").attrs["value"]; got != saved {
		t.Errorf("origin 应转义并还原已保存值，实际 %q", got)
	}
	if got := inputByName(t, escapedTags, "expectedOrigin").attrs["value"]; got != saved {
		t.Errorf("expectedOrigin 应转义并还原已保存值，实际 %q", got)
	}
	for _, tg := range parseTags(escapedDoc) {
		for name := range tg.attrs {
			if strings.HasPrefix(name, "on") || name == "autofocus" {
				t.Errorf("已保存地址不得注入属性 %q", name)
			}
		}
	}
	if n := len(scriptPattern.FindAllString(escapedDoc, -1)); n != 1 {
		t.Errorf("已保存地址不得注入脚本，实际 %d 个", n)
	}
}

func TestReadyUnavailableAndEmptyStates(t *testing.T) {
	admins := []adminAccount{{ID: 5, Username: "secret-admin-sentinel"}}
	t.Run("外部地址不可用", func(t *testing.T) {
		doc := renderPage(t, pageData{State: "ready", CSRF: "token", PanelPort: 42080, PanelURL: "https://active.example.com", SavedOrigin: "https://hidden-saved-sentinel.example.com", OriginUnavailable: true, Admins: admins})
		if _, _, ok := findForm(doc, "save-origin"); ok {
			t.Error("OriginUnavailable 时不应渲染保存地址表单")
		}
		if _, _, ok := findForm(doc, "reset-password"); !ok {
			t.Error("地址配置不可用时重置密码应仍可用")
		}
		for _, banned := range []string{`name="origin"`, `name="expectedOrigin"`, "hidden-saved-sentinel.example.com", "保存外部访问地址"} {
			if strings.Contains(doc, banned) {
				t.Errorf("OriginUnavailable 时不应出现 %q", banned)
			}
		}
		if !strings.Contains(doc, "暂时无法读取或修改外部访问地址配置") {
			t.Error("应说明无法读取或修改外部访问地址配置")
		}
		if anchor, _ := anchorByID(t, doc, "enter-panel"); anchor["href"] != "https://active.example.com" {
			t.Errorf("入口应保持当前生效地址: %v", anchor)
		}
	})
	t.Run("管理员列表不可用", func(t *testing.T) {
		doc := renderPage(t, pageData{State: "ready", CSRF: "token", PanelPort: 42080, SavedOrigin: "https://saved.example.com", AdminsUnavailable: true, Admins: admins})
		if _, _, ok := findForm(doc, "reset-password"); ok {
			t.Error("AdminsUnavailable 时不应渲染重置密码表单")
		}
		if _, _, ok := findForm(doc, "save-origin"); !ok {
			t.Error("管理员列表不可用时保存地址应仍可用")
		}
		for _, banned := range []string{`name="accountId"`, "secret-admin-sentinel", ">重置密码<"} {
			if strings.Contains(doc, banned) {
				t.Errorf("AdminsUnavailable 时不应出现 %q", banned)
			}
		}
		if !strings.Contains(doc, "暂时无法读取管理员账号列表") {
			t.Error("应说明无法读取管理员账号列表")
		}
	})
	t.Run("两项维护均不可用", func(t *testing.T) {
		doc := renderPage(t, pageData{State: "ready", CSRF: "secret-csrf-sentinel", PanelPort: 42080, PanelURL: "https://active.example.com", AdminsUnavailable: true, OriginUnavailable: true, Admins: admins})
		assertNoActiveControls(t, doc)
		if _, _, ok := findForm(doc, "reset-password"); ok {
			t.Error("两项不可用时不应有表单")
		}
		if !strings.Contains(doc, "暂时无法读取管理员账号列表") || !strings.Contains(doc, "暂时无法读取或修改外部访问地址配置") {
			t.Error("应分别说明两项维护不可用的原因")
		}
		if strings.Contains(doc, "secret-admin-sentinel") || strings.Contains(doc, "secret-csrf-sentinel") {
			t.Error("不可用状态不应泄露账号或 CSRF")
		}
		if anchor, _ := anchorByID(t, doc, "enter-panel"); anchor["href"] != "https://active.example.com" {
			t.Error("维护不可用时入口应仍可用")
		}
		if len(scriptPattern.FindAllString(doc, -1)) != 1 {
			t.Error("入口脚本应保留")
		}
	})
	t.Run("没有可重置账号", func(t *testing.T) {
		doc := renderPage(t, pageData{State: "ready", CSRF: "token", PanelPort: 42080, SavedOrigin: "https://saved.example.com"})
		if _, _, ok := findForm(doc, "reset-password"); ok {
			t.Error("没有账号时不应渲染重置表单")
		}
		if _, _, ok := findForm(doc, "save-origin"); !ok {
			t.Error("没有账号不影响地址表单")
		}
		if !strings.Contains(doc, "没有可重置的超级管理员账号") || strings.Contains(doc, `name="accountId"`) {
			t.Error("应显示空账号说明且不渲染账号选择框")
		}
	})
}

func TestNoticeSuccessAndErrorStates(t *testing.T) {
	message := `后端反馈：<b>已保存</b> & "核对"`
	for _, state := range []string{"setup", "ready", "retry"} {
		for _, success := range []bool{false, true} {
			doc := renderPage(t, pageData{State: state, Message: message, Success: success, CSRF: "token", PanelPort: 42080, Admins: []adminAccount{{ID: 1, Username: "root"}}, SavedOrigin: "https://saved.example.com"})
			text, extraClass, role, shown := noticeOf(doc)
			if !shown || text != message {
				t.Fatalf("%s 有 Message 时应转义展示，实际 %q（存在=%v）", state, text, shown)
			}
			if success && (extraClass != " notice--ok" || role != "status") {
				t.Errorf("%s 成功提示应使用成功样式与 status，实际 %q/%q", state, extraClass, role)
			}
			if !success && (extraClass != "" || role != "alert") {
				t.Errorf("%s 错误提示应使用默认错误样式与 alert，实际 %q/%q", state, extraClass, role)
			}
			if strings.Contains(doc, "<b>已保存</b>") {
				t.Error("提示文本中的标签不得原样输出")
			}
		}
		doc := renderPage(t, pageData{State: state, CSRF: "token", PanelPort: 42080, Admins: []adminAccount{{ID: 1, Username: "root"}}, SavedOrigin: "https://saved.example.com"})
		if _, _, _, shown := noticeOf(doc); shown {
			t.Errorf("%s 空 Message 不应渲染提示区", state)
		}
	}
}

func TestOpenScriptOnlyFillsDefaultEntry(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位测试文件路径")
	}
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(file), "web", "open.js"))
	if err != nil {
		t.Fatalf("读取 open.js 失败: %v", err)
	}
	src := string(raw)
	for _, want := range []string{
		"document.currentScript",
		`getAttribute("data-panel-port")`,
		"port < 1024 || port > 65535",
		`getElementById("enter-panel")`,
		`hasAttribute("data-panel-default")`,
		`link.setAttribute("href", "http://" + host + ":" + port + "/")`,
		`host.indexOf(":") !== -1 && host.charAt(0) !== "["`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("open.js 缺少必需逻辑片段 %q", want)
		}
	}
	for name, pattern := range map[string]string{
		"自动跳转":   `location\s*\.\s*(replace|assign|reload)\b`,
		"读取地址栏":  `location\s*\.\s*(href|search|hash)\b`,
		"读取查询参数": `URLSearchParams`,
		"触发点击":   `\.click\s*\(`,
		"打开新窗口":  `window\s*\.\s*open\b`,
	} {
		if regexp.MustCompile(pattern).MatchString(src) {
			t.Errorf("open.js 不得包含 %s 逻辑（%s）", name, pattern)
		}
	}
	if got := regexp.MustCompile(`location\.[a-zA-Z]+`).FindAllString(src, -1); len(got) != 1 || got[0] != "location.hostname" {
		t.Errorf("open.js 只应读取 location.hostname，实际 %v", got)
	}
	if got := strings.Count(src, "setAttribute("); got != 1 {
		t.Errorf("open.js 只应写入入口 href 一次，实际 setAttribute 调用 %d 次", got)
	}
}
