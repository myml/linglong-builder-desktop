package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sashabaranov/go-openai"
)

// newAITestApp 返回一个把 AI 配置文件指向临时目录的 App，并自动清理。
func newAITestApp(t *testing.T) *App {
	t.Helper()
	old := aiFilePathOverride
	aiFilePathOverride = filepath.Join(t.TempDir(), "ai.json")
	t.Cleanup(func() { aiFilePathOverride = old })
	return &App{}
}

func TestChatBaseURL(t *testing.T) {
	cases := []struct{ in, want string }{
		{"https://api.deepseek.com", "https://api.deepseek.com/v1"},
		{"https://api.deepseek.com/", "https://api.deepseek.com/v1"},
		{"https://api.deepseek.com/v1", "https://api.deepseek.com/v1"},
		{"https://api.openai.com/v1", "https://api.openai.com/v1"},
		{"https://dashscope.aliyuncs.com/compatible-mode/v1", "https://dashscope.aliyuncs.com/compatible-mode/v1"},
		{"http://localhost:11434/v1", "http://localhost:11434/v1"},
		{"https://example.com/v1/chat/completions", "https://example.com/v1"},
		{"https://example.com/custom/chat/completions", "https://example.com/custom/v1"},
	}
	for _, c := range cases {
		if got := chatBaseURL(c.in); got != c.want {
			t.Errorf("chatBaseURL(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestAISettingsSaveLoadAndMask(t *testing.T) {
	app := newAITestApp(t)

	// 未配置时读取返回空值，不报错。
	got, err := app.GetAISettings()
	if err != nil {
		t.Fatalf("GetAISettings (unset): %v", err)
	}
	if got["apiKeySet"] != "false" {
		t.Fatalf("apiKeySet = %q, want false", got["apiKeySet"])
	}

	// 保存后：baseURL / model 回显，apiKeySet=true，密钥不出现。
	got, err = app.SaveAISettings("https://api.deepseek.com", "sk-test-123", "deepseek-chat")
	if err != nil {
		t.Fatalf("SaveAISettings: %v", err)
	}
	if got["baseURL"] != "https://api.deepseek.com" || got["model"] != "deepseek-chat" || got["apiKeySet"] != "true" {
		t.Fatalf("saved view = %v", got)
	}
	for _, v := range got {
		if strings.Contains(v, "sk-test-123") {
			t.Fatalf("api key leaked in saved view: %v", got)
		}
	}

	// 落盘文件权限应仅限当前用户，且内容含密钥。
	data, err := os.ReadFile(aiSettingsFile())
	if err != nil {
		t.Fatalf("read ai.json: %v", err)
	}
	if !strings.Contains(string(data), "sk-test-123") {
		t.Fatal("ai.json missing api key")
	}
	if info, err := os.Stat(aiSettingsFile()); err == nil && info.Mode().Perm() != 0o600 {
		t.Fatalf("ai.json mode = %o, want 600", info.Mode().Perm())
	}

	// apiKey 传空：保持已有密钥，只更新其它字段。
	got, err = app.SaveAISettings("https://api.deepseek.com/v1", "", "deepseek-reasoner")
	if err != nil {
		t.Fatalf("SaveAISettings (keep key): %v", err)
	}
	if got["baseURL"] != "https://api.deepseek.com/v1" || got["model"] != "deepseek-reasoner" || got["apiKeySet"] != "true" {
		t.Fatalf("updated view = %v", got)
	}
	data, _ = os.ReadFile(aiSettingsFile())
	if !strings.Contains(string(data), "sk-test-123") {
		t.Fatal("api key lost after update with empty key")
	}

	// 空 baseURL / model 校验。
	if _, err := app.SaveAISettings("", "key", "model"); err == nil {
		t.Fatal("expected error for empty baseURL")
	}
	if _, err := app.SaveAISettings("https://x", "key", " "); err == nil {
		t.Fatal("expected error for empty model")
	}
}

// aiMockServer 返回一个 OpenAI 兼容 mock 服务端：断言请求路径与 Bearer 头，
// 并按给定状态码与响应体回包。check 可进一步检查解析后的请求。
func aiMockServer(t *testing.T, status int, body string, check func(req openai.ChatCompletionRequest, raw string)) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		if auth := r.Header.Get("Authorization"); auth != "Bearer sk-test-123" {
			t.Errorf("Authorization = %q", auth)
		}
		raw, _ := io.ReadAll(r.Body)
		var req openai.ChatCompletionRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			t.Errorf("bad request body: %v", err)
		}
		if check != nil {
			check(req, string(raw))
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
}

// chatWith 是测试里调用 AIChat 的简写：dir 为项目目录，prompt 为用户消息。
func chatWith(app *App, session, dir, yaml, prompt string) (string, error) {
	return app.AIChat(session, dir, yaml, "", "", "", "", []AIChatMessage{{Role: "user", Content: prompt}})
}

// TestChatStreamIntegration 验证对话接口的流式输出：system 提示词带项目上下文、
// 历史消息顺序正确、增量内容拼接成完整回复。
func TestChatStreamIntegration(t *testing.T) {
	app := newAITestApp(t)
	proj := t.TempDir()

	streamBody := "data: {\"choices\":[{\"delta\":{\"content\":\"## 结论\"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"content\":\"\\n缺少依赖\"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n" +
		"data: [DONE]\n\n"

	srv := aiMockServer(t, http.StatusOK, streamBody, func(req openai.ChatCompletionRequest, raw string) {
		if req.Model != "deepseek-chat" {
			t.Errorf("model = %q", req.Model)
		}
		if !req.Stream {
			t.Errorf("stream = %v, want true", req.Stream)
		}
		if len(req.Messages) != 2 || req.Messages[0].Role != "system" || req.Messages[1].Role != "user" {
			t.Fatalf("messages = %+v", req.Messages)
		}
		if !strings.Contains(req.Messages[0].Content, proj) {
			t.Errorf("system prompt missing project dir: %q", req.Messages[0].Content)
		}
		if !strings.Contains(req.Messages[0].Content, "runtime: org.deepin.Runtime") {
			t.Errorf("system prompt missing yaml context: %q", req.Messages[0].Content)
		}
		if req.Messages[1].Content != "gcc: not found，怎么办" {
			t.Errorf("user message = %q", req.Messages[1].Content)
		}
	})
	defer srv.Close()

	if _, err := app.SaveAISettings(srv.URL, "sk-test-123", "deepseek-chat"); err != nil {
		t.Fatalf("SaveAISettings(mock): %v", err)
	}

	out, err := chatWith(app, "sess-1", proj, "runtime: org.deepin.Runtime\n", "gcc: not found，怎么办")
	if err != nil {
		t.Fatalf("AIChat: %v", err)
	}
	if out != "## 结论\n缺少依赖" {
		t.Fatalf("out = %q", out)
	}
}

// TestChatNonStreamFallback 验证服务端忽略 stream:true、直接返回普通 JSON 时，
// 自动回退为普通请求（第二次请求 stream=false）并拿到完整内容。
func TestChatNonStreamFallback(t *testing.T) {
	app := newAITestApp(t)
	proj := t.TempDir()
	reqCount := 0
	var streamFlags []bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqCount++
		raw, _ := io.ReadAll(r.Body)
		var req openai.ChatCompletionRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			t.Fatalf("bad request: %v", err)
		}
		streamFlags = append(streamFlags, req.Stream)
		fmt.Fprint(w, `{"choices":[{"message":{"content":"## 修复建议\n安装依赖"}}]}`)
	}))
	defer srv.Close()
	if _, err := app.SaveAISettings(srv.URL, "sk-test-123", "deepseek-chat"); err != nil {
		t.Fatalf("SaveAISettings: %v", err)
	}
	out, err := chatWith(app, "sess-2", proj, "", "boom")
	if err != nil {
		t.Fatalf("AIChat: %v", err)
	}
	if out != "## 修复建议\n安装依赖" {
		t.Fatalf("out = %q", out)
	}
	if reqCount != 2 || !streamFlags[0] || streamFlags[1] {
		t.Fatalf("expected stream then non-stream retry, got %d requests flags %v", reqCount, streamFlags)
	}
}

// TestChatHTTPError 验证鉴权失败时错误信息对用户友好（提示检查 API Key）。
func TestChatHTTPError(t *testing.T) {
	app := newAITestApp(t)
	srv := aiMockServer(t, http.StatusUnauthorized, `{"error":{"message":"bad key"}}`, nil)
	defer srv.Close()
	if _, err := app.SaveAISettings(srv.URL, "sk-test-123", "deepseek-chat"); err != nil {
		t.Fatalf("SaveAISettings: %v", err)
	}
	_, err := chatWith(app, "s", t.TempDir(), "", "log")
	if err == nil || !strings.Contains(err.Error(), "API Key 无效") {
		t.Fatalf("expected friendly 401 error, got %v", err)
	}
}

// TestChatWithoutAPIKey 验证本地 Ollama 等服务不需要 API Key：未配置 Key 时
// 请求不携带有效鉴权头。
func TestChatWithoutAPIKey(t *testing.T) {
	app := newAITestApp(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if auth := r.Header.Get("Authorization"); auth != "" && auth != "Bearer " {
			t.Errorf("unexpected Authorization header: %q", auth)
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"建议更新 base 镜像"}}]}`)
	}))
	defer srv.Close()

	if _, err := app.SaveAISettings(srv.URL, "", "llama3"); err != nil {
		t.Fatalf("SaveAISettings: %v", err)
	}
	out, err := chatWith(app, "s", t.TempDir(), "", "some log")
	if err != nil {
		t.Fatalf("AIChat: %v", err)
	}
	if out != "建议更新 base 镜像" {
		t.Fatalf("out = %q", out)
	}
}

// TestChatToolLoop 验证完整工具调用循环：第一轮模型要求调用 read_file，
// 后端执行并把结果以 role:tool 消息回传（assistant 消息必须在 tool 消息之前）；
// 第二轮模型给出最终结论。
func TestChatToolLoop(t *testing.T) {
	app := newAITestApp(t)
	proj := t.TempDir()
	if err := os.WriteFile(filepath.Join(proj, "linglong.yaml"), []byte("version: \"1\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	reqCount := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req openai.ChatCompletionRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			t.Fatalf("bad request: %v", err)
		}
		reqCount++
		switch reqCount {
		case 1:
			body := "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call-1\",\"function\":{\"name\":\"read_file\",\"arguments\":\"{\\\"path\\\":\\\"\"}}]}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"linglong.yaml\\\"}\"}}]}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\n" +
				"data: [DONE]\n\n"
			fmt.Fprint(w, body)
		case 2:
			// 第二轮应包含：assistant 消息（带回 tool_calls）+ tool 消息（读取结果），
			// 且 assistant 必须排在 tool 之前（协议顺序）。
			assistantIdx, toolIdx := -1, -1
			for i, m := range req.Messages {
				if m.Role == "assistant" && len(m.ToolCalls) == 1 && m.ToolCalls[0].ID == "call-1" {
					assistantIdx = i
				}
				if m.Role == "tool" && m.ToolCallID == "call-1" && strings.Contains(m.Content, "version: \"1\"") {
					toolIdx = i
				}
			}
			if assistantIdx < 0 || toolIdx < 0 {
				t.Fatalf("request 2 missing assistant/tool messages: %+v", req.Messages)
			}
			if assistantIdx > toolIdx {
				t.Fatalf("assistant message must precede tool message (got assistant idx %d, tool idx %d)", assistantIdx, toolIdx)
			}
			body := "data: {\"choices\":[{\"delta\":{\"content\":\"## 结论\\n版本号已确认\"}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{\"content\":\"\\n修复完成\"}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n" +
				"data: [DONE]\n\n"
			fmt.Fprint(w, body)
		default:
			t.Fatalf("unexpected extra request %d", reqCount)
		}
	}))
	defer srv.Close()

	if _, err := app.SaveAISettings(srv.URL, "sk-test-123", "deepseek-chat"); err != nil {
		t.Fatalf("SaveAISettings: %v", err)
	}
	out, err := chatWith(app, "sess-tool", proj, "", "boom")
	if err != nil {
		t.Fatalf("AIChat: %v", err)
	}
	if out != "## 结论\n版本号已确认\n修复完成" {
		t.Fatalf("out = %q", out)
	}
	if reqCount != 2 {
		t.Fatalf("reqCount = %d, want 2", reqCount)
	}
}

// TestStreamReasoningContent 验证推理模型的 reasoning_content 会被累积解析
// （思考内容与正文分开返回，不混入正文）。
func TestStreamReasoningContent(t *testing.T) {
	app := newAITestApp(t)
	body := "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"先\"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"分析\"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"content\":\"## 结论\"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n" +
		"data: [DONE]\n\n"
	srv := aiMockServer(t, http.StatusOK, body, nil)
	defer srv.Close()
	if _, err := app.SaveAISettings(srv.URL, "sk-test-123", "deepseek-chat"); err != nil {
		t.Fatalf("SaveAISettings: %v", err)
	}
	out, err := chatWith(app, "sess-r", t.TempDir(), "", "log")
	if err != nil {
		t.Fatalf("AIChat: %v", err)
	}
	if out != "## 结论" {
		t.Fatalf("out = %q (推理内容不应混入正文)", out)
	}
}

func TestProjectPath(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		in      string
		wantErr bool
	}{
		{"linglong.yaml", false},
		{"build/build.sh", false},
		{"", false},
		{".", false},
		{"sub/../a.txt", false},
		{"/etc/passwd", true},
		{"../escape", true},
		{"../../etc", true},
		{"~/x", true},
		{"C:/windows", true},
		{"c:/windows", true},
	}
	for _, c := range cases {
		if _, err := projectPath(dir, c.in); (err != nil) != c.wantErr {
			t.Errorf("projectPath(%q) err = %v, wantErr %v", c.in, err, c.wantErr)
		}
	}
	full, err := projectPath(dir, "sub/../a.txt")
	if err != nil || full != filepath.Join(dir, "a.txt") {
		t.Fatalf("projectPath clean = %q, err %v", full, err)
	}
}

func TestExecuteToolFiles(t *testing.T) {
	app := &App{}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "linglong.yaml"), []byte("version: \"1\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}

	// read_file：读到内容；越界路径被拒绝。
	out := app.executeToolForAI("test-session", dir, "read_file", `{"path":"linglong.yaml"}`)
	if !strings.Contains(out, "version: \"1\"") {
		t.Fatalf("read_file out = %q", out)
	}
	out = app.executeToolForAI("test-session", dir, "read_file", `{"path":"../outside"}`)
	if !strings.Contains(out, "错误") || !strings.Contains(out, "超出项目目录") {
		t.Fatalf("escape read out = %q", out)
	}

	// list_files：列出目录与文件；子目录条目再单独列出。
	out = app.executeToolForAI("test-session", dir, "list_files", `{"path":"."}`)
	if !strings.Contains(out, "linglong.yaml") || !strings.Contains(out, "sub/") {
		t.Fatalf("list_files out = %q", out)
	}
	out = app.executeToolForAI("test-session", dir, "list_files", `{"path":"sub"}`)
	if !strings.Contains(out, "a.txt") {
		t.Fatalf("list_files sub out = %q", out)
	}

	// write_file：写入并覆盖。
	out = app.executeToolForAI("test-session", dir, "write_file", `{"path":"build.sh","content":"#!/bin/bash\necho hi"}`)
	if !strings.Contains(out, "已写入") {
		t.Fatalf("write_file out = %q", out)
	}
	data, err := os.ReadFile(filepath.Join(dir, "build.sh"))
	if err != nil || string(data) != "#!/bin/bash\necho hi" {
		t.Fatalf("written = %q, err %v", string(data), err)
	}

	// 缺参数与未知工具。
	out = app.executeToolForAI("test-session", dir, "read_file", `{}`)
	if !strings.Contains(out, "缺少 path") {
		t.Fatalf("missing param out = %q", out)
	}
	out = app.executeToolForAI("test-session", dir, "rm_rf", `{}`)
	if !strings.Contains(out, "未知工具") {
		t.Fatalf("unknown tool out = %q", out)
	}
}

func TestTruncation(t *testing.T) {
	long := strings.Repeat("a", maxLogChars+5000)
	cut := truncateTail(long, maxLogChars)
	prefix := "[已截断较早输出]\n"
	if len([]rune(cut)) != maxLogChars+len([]rune(prefix)) {
		t.Fatalf("truncateTail length = %d, want %d", len([]rune(cut)), maxLogChars+len([]rune(prefix)))
	}
	if !strings.HasPrefix(cut, prefix) || !strings.HasSuffix(cut, "a") {
		t.Fatalf("truncateTail boundary wrong")
	}

	// 中文（多字节）边界截断不产生乱码：截断后的字符串必须是合法 UTF-8。
	zh := strings.Repeat("错误日志", 20000)
	cut = truncateTail(zh, 100)
	if !strings.HasPrefix(cut, "[已截断较早输出]") {
		t.Fatalf("truncateTail prefix wrong")
	}
	if !strings.HasSuffix(cut, "日志") {
		t.Fatalf("truncateTail rune boundary wrong: %q", cut[len(cut)-20:])
	}

	head := truncateHead(strings.Repeat("b", 300), 100)
	if !strings.HasPrefix(head, strings.Repeat("b", 100)) || !strings.Contains(head, "已截断") {
		t.Fatalf("truncateHead wrong: %q", head[:20])
	}
}

// TestAIChat 验证对话接口：系统提示词带项目上下文、历史按序发送、
// 模型可调用工具，且未配置/未开项目/历史非法时报错。
// TestPromptsEmbedded 校验提示词文件确实被 go:embed 进二进制（路径/文件名改动
// 忘记同步时会在编译期或这里暴露），并且关键约束还在。
func TestPromptsEmbedded(t *testing.T) {
	if len(aiChatSystemPrompt) == 0 {
		t.Fatal("embedded chat prompt must not be empty")
	}
	for _, want := range []string{"read_file", "write_file", "build", "export", "builder_ui", "script.build", "env_vars", "pre_exec"} {
		if !strings.Contains(aiChatSystemPrompt, want) {
			t.Errorf("chat prompt missing %q", want)
		}
	}
}

func TestAIChat(t *testing.T) {
	app := newAITestApp(t)
	proj := t.TempDir()
	if err := os.WriteFile(filepath.Join(proj, "linglong.yaml"), []byte("package:\n  name: demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 未配置 AI 服务。
	if _, err := app.AIChat("s", proj, "", "", "", "", "", []AIChatMessage{{Role: "user", Content: "hi"}}); err == nil || !strings.Contains(err.Error(), "尚未配置") {
		t.Fatalf("expected unconfigured error, got %v", err)
	}
	if _, err := app.SaveAISettings("http://127.0.0.1:1/v1", "sk-test-123", "deepseek-chat"); err != nil {
		t.Fatal(err)
	}
	// 未打开项目。
	if _, err := app.AIChat("s", "", "", "", "", "", "", []AIChatMessage{{Role: "user", Content: "hi"}}); err == nil || !strings.Contains(err.Error(), "尚未打开项目") {
		t.Fatalf("expected no-project error, got %v", err)
	}
	// 历史最后一条不是用户消息。
	if _, err := app.AIChat("s", proj, "", "", "", "", "", []AIChatMessage{{Role: "assistant", Content: "hi"}}); err == nil || !strings.Contains(err.Error(), "最后一条") {
		t.Fatalf("expected history error, got %v", err)
	}

	// 第一轮返回工具调用（read_file），第二轮给结论。
	var reqCount int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqCount++
		raw, _ := io.ReadAll(r.Body)
		var req openai.ChatCompletionRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			t.Fatalf("bad request: %v", err)
		}
		if len(req.Messages) < 2 {
			t.Fatalf("messages = %d", len(req.Messages))
		}
		if req.Messages[0].Role != "system" || !strings.Contains(req.Messages[0].Content, proj) {
			t.Errorf("system prompt missing project dir: %q", req.Messages[0].Content)
		}
		// 历史消息应按序出现在 system 之后。
		if req.Messages[1].Content != "帮我看看配置" {
			t.Errorf("history[1] = %q", req.Messages[1].Content)
		}
		switch reqCount {
		case 1:
			body := "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_1\",\"type\":\"function\",\"function\":{\"name\":\"read_file\",\"arguments\":\"{\\\"path\\\":\\\"linglong.yaml\\\"}\"}}]}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\n" +
				"data: [DONE]\n\n"
			fmt.Fprint(w, body)
		default:
			// 校验工具结果已回传。
			found := false
			for _, m := range req.Messages {
				if m.Role == "tool" && strings.Contains(m.Content, "demo") {
					found = true
				}
			}
			if !found {
				t.Errorf("tool result not sent back")
			}
			body := "data: {\"choices\":[{\"delta\":{\"content\":\"配置是 package.name: demo\"}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n" +
				"data: [DONE]\n\n"
			fmt.Fprint(w, body)
		}
	}))
	defer srv.Close()
	if _, err := app.SaveAISettings(srv.URL, "sk-test-123", "deepseek-chat"); err != nil {
		t.Fatal(err)
	}
	out, err := app.AIChat("chat-1", proj, "package:\n  name: demo\n", "", "build", "boom", "", []AIChatMessage{{Role: "user", Content: "帮我看看配置"}})
	if err != nil {
		t.Fatalf("AIChat: %v", err)
	}
	if out != "配置是 package.name: demo" {
		t.Fatalf("out = %q", out)
	}
	if reqCount != 2 {
		t.Fatalf("reqCount = %d, want 2", reqCount)
	}
}

func TestListAIModels(t *testing.T) {
	app := newAITestApp(t)

	// 空 base_url：直接报错，不请求。
	if _, err := app.ListAIModels("  ", "sk"); err == nil || !strings.Contains(err.Error(), "base_url") {
		t.Fatalf("expected base_url error, got %v", err)
	}

	// 成功：返回模型 id 列表（忽略无 id 的条目）。
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if auth := r.Header.Get("Authorization"); auth != "Bearer sk-test-123" {
			t.Errorf("Authorization = %q", auth)
		}
		fmt.Fprint(w, `{"data":[{"id":"deepseek-flash"},{"id":"deepseek-chat"},{"object":"model"}]}`)
	}))
	defer okSrv.Close()
	list, err := app.ListAIModels(okSrv.URL, "sk-test-123")
	if err != nil {
		t.Fatalf("ListAIModels: %v", err)
	}
	if len(list) != 2 || list[0] != "deepseek-flash" || list[1] != "deepseek-chat" {
		t.Fatalf("list = %v", list)
	}

	// Key 传空时回退使用已保存配置里的 Key（前端不持有 Key）。
	if _, err := app.SaveAISettings(okSrv.URL, "sk-test-123", "deepseek-flash"); err != nil {
		t.Fatal(err)
	}
	if _, err := app.ListAIModels(okSrv.URL, ""); err != nil {
		t.Fatalf("empty key should fall back to saved key, got %v", err)
	}

	// 列表接口要求认证（401）：错误应明确提示先检查/填写 API Key。
	authSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":{"message":"Invalid API key"}}`)
	}))
	defer authSrv.Close()
	_, err = app.ListAIModels(authSrv.URL, "")
	if err == nil || !strings.Contains(err.Error(), "API Key") {
		t.Fatalf("expected auth hint, got %v", err)
	}
}

func TestTestAIConnection(t *testing.T) {
	app := newAITestApp(t)

	// 未配置。
	r, err := app.TestAIConnection()
	if err != nil {
		t.Fatalf("TestAIConnection (unset): %v", err)
	}
	if r["ok"] != "false" {
		t.Fatalf("unset ok = %q", r["ok"])
	}

	// 成功。
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("path = %q", r.URL.Path)
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"pong"}}]}`)
	}))
	defer okSrv.Close()
	if _, err := app.SaveAISettings(okSrv.URL, "sk-test-123", "deepseek-chat"); err != nil {
		t.Fatalf("SaveAISettings: %v", err)
	}
	r, err = app.TestAIConnection()
	if err != nil {
		t.Fatalf("TestAIConnection: %v", err)
	}
	if r["ok"] != "true" || !strings.Contains(r["message"], "deepseek-chat") {
		t.Fatalf("ok result = %v", r)
	}

	// 格式不符合规范（缺 choices）。
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"unexpected":true}`)
	}))
	defer badSrv.Close()
	if _, err := app.SaveAISettings(badSrv.URL, "sk-test-123", "deepseek-chat"); err != nil {
		t.Fatalf("SaveAISettings: %v", err)
	}
	r, err = app.TestAIConnection()
	if err != nil {
		t.Fatalf("TestAIConnection: %v", err)
	}
	if r["ok"] != "false" || !strings.Contains(r["message"], "OpenAI 兼容") {
		t.Fatalf("bad result = %v", r)
	}
}

func TestToolResultFormat(t *testing.T) {
	got := toolResult(0, "构建成功", "line1\nline2")
	for _, want := range []string{"exit_code: 0", "message: 构建成功", "--- 日志 ---", "line1"} {
		if !strings.Contains(got, want) {
			t.Fatalf("toolResult 缺少 %q：\n%s", want, got)
		}
	}
	// 没有日志时不出现日志分隔行。
	if strings.Contains(toolResult(1, "构建失败，详见日志", ""), "--- 日志 ---") {
		t.Fatal("空日志不应输出日志分隔行")
	}
}

func TestToolMessage(t *testing.T) {
	got := toolSummary("build", `{}`, toolResult(0, "构建成功", "out"))
	if got != "构建成功" {
		t.Fatalf("toolSummary(build) = %q，想要 构建成功", got)
	}
	got = toolSummary("run", `{}`, toolResult(0, "应用启动成功，已持续运行 10 秒未退出", "out"))
	if !strings.Contains(got, "启动成功") {
		t.Fatalf("toolSummary(run) = %q，想要包含 启动成功", got)
	}
	// 文件类工具仍然只显示路径，不泄漏内容。
	if got := toolSummary("read_file", `{"path":"linglong.yaml"}`, "version: \"1\""); got != "linglong.yaml" {
		t.Fatalf("toolSummary(read_file) = %q", got)
	}
}

func TestToolResultStatus(t *testing.T) {
	got := toolResultWithStatus("running", 0, "应用没有退出，仍在运行", "log")
	for _, want := range []string{"exit_code: 0", "status: running", "message: 应用没有退出，仍在运行"} {
		if !strings.Contains(got, want) {
			t.Fatalf("缺少 %q：\n%s", want, got)
		}
	}
	// 普通工具结果不带 status 行。
	if strings.Contains(toolResult(0, "构建成功", ""), "status:") {
		t.Fatal("build/export 结果不应输出 status")
	}
	// 摘要仍取 message 行。
	if got := toolSummary("run", `{}`, toolResultWithStatus("running", 0, "应用没有退出，仍在运行", "")); got != "应用没有退出，仍在运行" {
		t.Fatalf("toolSummary(run) = %q", got)
	}
}
