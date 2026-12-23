package main_test

import (
	"bytes"
	"html"
	"html/template"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

type pageData struct {
	State     string
	Message   string
	Username  string
	CSRF      string
	PanelPort uint16
}

type tag struct {
	name  string
	attrs map[string]string
}

var (
	tagPattern    = regexp.MustCompile(`(?s)<([a-zA-Z][a-zA-Z0-9-]*)(\s[^<>]*)?>`)
	attrPattern   = regexp.MustCompile(`([a-zA-Z_:][a-zA-Z0-9_:.-]*)(?:\s*=\s*"([^"]*)")?`)
	scriptPattern = regexp.MustCompile(`(?s)<script\b([^>]*)>(.*?)</script>`)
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
	match := regexp.MustCompile(`(?s)<p class="notice" role="alert">(.*?)</p>`).FindStringSubmatch(doc)
	if match == nil {
		return "", false
	}
	return html.UnescapeString(match[1]), true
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
	for _, banned := range []string{"<form", "<input", "<button", "type=\"password\"", "name=\"csrf\""} {
		if strings.Contains(doc, banned) {
			t.Errorf("此状态不应出现 %q", banned)
		}
	}
	for _, tg := range parseTags(doc) {
		if tg.name == "form" || tg.name == "input" || tg.name == "button" {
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
			`(?i)<a\b`,
			`(?i)\s(on[a-z]+|srcdoc)\s*=`,
			`(?i)javascript:`,
			`(?i)https?://`,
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
	if got := strings.Join(names, ","); got != "csrf,username,password,confirm" {
		t.Errorf("表单字段顺序或名称不符，实际为 %s", got)
	}

	csrfInput := inputByName(t, tags, "csrf")
	if csrfInput.attrs["type"] != "hidden" {
		t.Errorf("csrf 必须是 hidden，实际为 %q", csrfInput.attrs["type"])
	}
	if csrfInput.attrs["value"] != csrf {
		t.Errorf("csrf 值转义后应还原为原值，实际为 %q", csrfInput.attrs["value"])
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

func TestCompletedStatesHaveNoFormOrSecrets(t *testing.T) {
	cases := []struct {
		state string
		wants []string
		avoid []string
	}{
		{
			state: "ready",
			wants: []string{"GSManager 管理员已就绪", "管理员账号已设置完成", "无需再次设置", "正在同一标签页进入原版管理网页", "使用刚设置的管理员账号登录", "若页面没有自动进入", "配置端口", "42080"},
			avoid: []string{"重试启用", "飞牛应用中心", "回到飞牛桌面", "「GSManager 4」图标"},
		},
		{
			state: "retry",
			wants: []string{"面板尚未启动", "管理员账号已经创建并保存", "无需再次设置", "返回飞牛应用中心", "重试启用 GSManager 4", "回到飞牛桌面", "「GSManager 4」图标", "打开原版管理网页并登录"},
			avoid: []string{"创建管理员账号", "正在同一标签页进入", "配置端口", "42080"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.state, func(t *testing.T) {
			message := `后端反馈：<b>未能启动</b>`
			doc := renderPage(t, pageData{
				State:     tc.state,
				Message:   message,
				Username:  "leftover-user-must-not-render",
				CSRF:      "secret-csrf-must-not-render",
				PanelPort: 42080,
			})
			assertContainsAll(t, doc, tc.wants...)
			for _, unwanted := range []string{"leftover-user-must-not-render", "secret-csrf-must-not-render", "<b>未能启动</b>"} {
				if strings.Contains(doc, unwanted) {
					t.Errorf("此状态不应输出 %q", unwanted)
				}
			}
			assertNoActiveControls(t, doc)
			if tc.state == "ready" {
				scripts := scriptPattern.FindAllStringSubmatch(doc, -1)
				if len(scripts) != 1 || strings.TrimSpace(scripts[0][2]) != "" {
					t.Fatalf("ready 态应恰有一个无内联代码的外置脚本，实际 %d 个", len(scripts))
				}
				attrs := parseAttrs(scripts[0][1])
				if attrs["src"] != "/app/GSManager/setup/open.js" || attrs["data-panel-port"] != "42080" {
					t.Errorf("ready 态跳转脚本属性不符: %v", attrs)
				}
				if _, ok := attrs["defer"]; !ok {
					t.Error("ready 态跳转脚本应使用 defer")
				}
				if strings.Count(doc, "src=") != 1 || strings.Contains(doc, "href=") {
					t.Error("ready 态除唯一同源跳转脚本外不应引用其他资源")
				}
			} else {
				assertNoRedirectScript(t, doc)
			}
			for _, avoid := range tc.avoid {
				if strings.Contains(doc, avoid) {
					t.Errorf("此状态不应出现 %q", avoid)
				}
			}
			gotNotice, shown := noticeText(t, doc)
			if !shown || gotNotice != message {
				t.Errorf("可选反馈应转义展示，实际为 %q（存在=%v）", gotNotice, shown)
			}
			if len(regexp.MustCompile(`<h1\b`).FindAllString(doc, -1)) != 1 {
				t.Error("每个状态应恰有一个 h1")
			}
		})
	}
}

func TestUnknownStateNeverRendersForm(t *testing.T) {
	for _, state := range []string{"", "SETUP", "ready ", "other", "<script>"} {
		doc := renderPage(t, pageData{
			State:     state,
			Message:   "无法确认当前状态",
			Username:  "leftover-user",
			CSRF:      "secret-csrf",
			PanelPort: 42080,
		})
		assertNoActiveControls(t, doc)
		assertNoRedirectScript(t, doc)
		assertContainsAll(t, doc, "设置状态暂不可用", "重新打开 GSManager 4 的首次设置入口")
		if strings.Contains(doc, "leftover-user") || strings.Contains(doc, "secret-csrf") || strings.Contains(doc, "42080") {
			t.Errorf("未知状态 %q 不应输出用户名、CSRF 或面板端口", state)
		}
		if got, shown := noticeText(t, doc); !shown || got != "无法确认当前状态" {
			t.Errorf("未知状态 %q 有 Message 时应转义展示", state)
		}
	}
}

func TestAllStatesKeepSemanticStructure(t *testing.T) {
	for _, state := range []string{"setup", "ready", "retry"} {
		t.Run(state, func(t *testing.T) {
			doc := renderPage(t, pageData{State: state, CSRF: "token", Username: "tester", Message: "公共反馈", PanelPort: 42080})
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
