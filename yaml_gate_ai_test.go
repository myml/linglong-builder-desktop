package main

// 本文件验证「写入门禁」在完整 AI 工具循环里的行为（而不只是纯函数）：
//   - 模型第一轮写丢字段的 linglong.yaml 被 G4 lost_field 拦下；
//   - 工具结果以 status/gate/message/hint 回传模型；
//   - 模型按提示补全后第二轮写入成功并落盘；
//   - 前端自动保存后的 notice 作为 role=system 消息插在用户消息之前；
//   - ai:config / ai:gate 的事件发射函数在测试环境（a.app == nil）下不 panic。
//
// mock OpenAI 服务端沿用 ai_test.go 的 SSE 协议（go-openai 流式解析）。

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

// sseToolCall 返回一轮「调用某个工具」的 SSE 响应。
// args 为工具参数 JSON；用 %q 转义成合法 JSON 字符串，避免手写转义出错。
func sseToolCall(id, name, args string) string {
	toolCall := fmt.Sprintf(`{"index":0,"id":%q,"type":"function","function":{"name":%q,"arguments":%q}}`, id, name, args)
	return "data: {\"choices\":[{\"delta\":{\"tool_calls\":[" + toolCall + "]}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\n" +
		"data: [DONE]\n\n"
}

// sseFinal 返回一轮「普通文本结论」的 SSE 响应。
func sseFinal(text string) string {
	data, _ := json.Marshal(map[string]any{
		"choices": []any{map[string]any{"delta": map[string]any{"content": text}}},
	})
	done, _ := json.Marshal(map[string]any{
		"choices": []any{map[string]any{"delta": map[string]any{}, "finish_reason": "stop"}},
	})
	return "data: " + string(data) + "\n\ndata: " + string(done) + "\n\ndata: [DONE]\n\n"
}

// writeFileArgs 构造 write_file 的工具参数 JSON。
// readAllString 读出请求体文本（mock 服务端解析用）。
func readAllString(r *http.Request) string {
	b, _ := io.ReadAll(r.Body)
	return string(b)
}

func writeFileArgs(t *testing.T, content string) string {
	t.Helper()
	args, err := json.Marshal(map[string]string{"path": "linglong.yaml", "content": content})
	if err != nil {
		t.Fatalf("marshal write_file args: %v", err)
	}
	return string(args)
}

// TestAIChatToolLoopGateBlocksThenRetries 验证门禁在真实工具循环里拦下丢字段的写入，
// 模型拿到 status: blocked / gate: lost_field 后补全字段重试成功。
func TestAIChatToolLoopGateBlocksThenRetries(t *testing.T) {
	app := newAITestApp(t)
	proj := t.TempDir()

	oldContent := normalizedGateYAML(t, gateBaseYAML)
	if err := os.WriteFile(filepath.Join(proj, "linglong.yaml"), []byte(oldContent), 0o644); err != nil {
		t.Fatal(err)
	}

	// 第一轮故意漏写 install / env_vars / pre_exec（键缺失，而不是显式空串）。
	lossy := gateYAMLWithUI("builder_ui:\n  script:\n    build: echo building\n")
	// 第二轮按 hint 补全，同时把构建脚本改成新版本（应产生一条 update diff）。
	fixed := gateYAMLWithUI(`builder_ui:
  script:
    build: echo building v2
    install: echo installing
  env_vars: export FOO=bar
  pre_exec: echo pre
`)

	reqCount := 0
	blockedSeen := false
	okSeen := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := readAllString(r)
		var req openai.ChatCompletionRequest
		if err := json.Unmarshal([]byte(raw), &req); err != nil {
			t.Errorf("bad request: %v", err)
		}
		reqCount++
		switch reqCount {
		case 1:
			// 前端自动保存后的系统通知应插在 system 上下文之后、user 之前。
			if len(req.Messages) != 3 ||
				req.Messages[0].Role != openai.ChatMessageRoleSystem ||
				req.Messages[1].Role != openai.ChatMessageRoleSystem ||
				req.Messages[2].Role != openai.ChatMessageRoleUser {
				t.Errorf("round 1 messages roles = %+v", req.Messages)
			} else if req.Messages[1].Content != "系统通知：表单已自动保存" {
				t.Errorf("notice message = %q", req.Messages[1].Content)
			}
			fmt.Fprint(w, sseToolCall("call-write-1", "write_file", writeFileArgs(t, lossy)))
		case 2:
			// 工具结果必须带门禁结构：status: blocked / gate: lost_field / hint。
			var toolMsg string
			for _, m := range req.Messages {
				if m.Role == "tool" && m.ToolCallID == "call-write-1" {
					toolMsg = m.Content
				}
			}
			if !strings.Contains(toolMsg, "status: blocked") || !strings.Contains(toolMsg, "gate: lost_field") {
				t.Errorf("round 2 tool result = %q", toolMsg)
			}
			if !strings.Contains(toolMsg, "hint:") {
				t.Errorf("blocked result missing hint: %q", toolMsg)
			}
			blockedSeen = true
			fmt.Fprint(w, sseToolCall("call-write-2", "write_file", writeFileArgs(t, fixed)))
		case 3:
			var toolMsg string
			for _, m := range req.Messages {
				if m.Role == "tool" && m.ToolCallID == "call-write-2" {
					toolMsg = m.Content
				}
			}
			if !strings.HasPrefix(toolMsg, "status: ok") {
				t.Errorf("round 3 tool result = %q", toolMsg)
			}
			// 返回给模型的 changed 行应带中文字段名与规范 key。
			if !strings.Contains(toolMsg, "构建脚本（builder_ui.script.build）") {
				t.Errorf("changed line missing label/key: %q", toolMsg)
			}
			okSeen = true
			fmt.Fprint(w, sseFinal("已补全安装脚本并更新构建脚本"))
		default:
			t.Errorf("unexpected extra request %d", reqCount)
		}
	}))
	defer srv.Close()

	if _, err := app.SaveAISettings(srv.URL, "sk-test-123", "deepseek-chat"); err != nil {
		t.Fatalf("SaveAISettings: %v", err)
	}
	out, err := app.AIChat("sess-gate", proj, oldContent, "", "build", "boom",
		"系统通知：表单已自动保存", []AIChatMessage{{Role: "user", Content: "帮我加上安装脚本"}})
	if err != nil {
		t.Fatalf("AIChat: %v", err)
	}
	if out != "已补全安装脚本并更新构建脚本" {
		t.Fatalf("out = %q", out)
	}
	if reqCount != 3 {
		t.Fatalf("reqCount = %d, want 3（拦截后应重试一次）", reqCount)
	}
	if !blockedSeen || !okSeen {
		t.Fatalf("blockedSeen=%v okSeen=%v", blockedSeen, okSeen)
	}

	// 落盘结果：第二轮内容生效，四个受保护字段都在，顶层 build 已合成。
	disk, err := os.ReadFile(filepath.Join(proj, "linglong.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	diskText := string(disk)
	for _, want := range []string{"echo building v2", "echo installing", "export FOO=bar", "echo pre"} {
		if !strings.Contains(diskText, want) {
			t.Errorf("disk content missing %q:\n%s", want, diskText)
		}
	}
	root := mustParseGateYAML(t, diskText)
	if v, ok := fieldNode(root, []string{"builder_ui", "script", "install"}); !ok || canonicalScalarText(v) != "echo installing" {
		t.Errorf("builder_ui.script.install not persisted: ok=%v", ok)
	}
}

// TestAIChatSendsNoticeAsSystemMessage 验证 notice 非空/为空两种情况下请求消息的组装。
func TestAIChatSendsNoticeAsSystemMessage(t *testing.T) {
	app := newAITestApp(t)
	proj := t.TempDir()

	var gotRoles []string
	var gotNotice string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := readAllString(r)
		var req openai.ChatCompletionRequest
		if err := json.Unmarshal([]byte(raw), &req); err != nil {
			t.Errorf("bad request: %v", err)
		}
		gotRoles = gotRoles[:0]
		for _, m := range req.Messages {
			gotRoles = append(gotRoles, m.Role)
		}
		if len(req.Messages) >= 3 && req.Messages[1].Role == openai.ChatMessageRoleSystem {
			gotNotice = req.Messages[1].Content
		}
		fmt.Fprint(w, sseFinal("好的"))
	}))
	defer srv.Close()

	if _, err := app.SaveAISettings(srv.URL, "sk-test-123", "deepseek-chat"); err != nil {
		t.Fatalf("SaveAISettings: %v", err)
	}

	if _, err := app.AIChat("sess-notice", proj, "", "", "", "", "系统通知：磁盘已同步", []AIChatMessage{{Role: "user", Content: "继续"}}); err != nil {
		t.Fatalf("AIChat(notice): %v", err)
	}
	if gotNotice != "系统通知：磁盘已同步" {
		t.Fatalf("notice = %q", gotNotice)
	}
	if len(gotRoles) != 3 || gotRoles[0] != "system" || gotRoles[1] != "system" || gotRoles[2] != "user" {
		t.Fatalf("roles with notice = %v", gotRoles)
	}

	// notice 为空时不插入额外 system 消息。
	if _, err := app.AIChat("sess-no-notice", proj, "", "", "", "", "", []AIChatMessage{{Role: "user", Content: "继续"}}); err != nil {
		t.Fatalf("AIChat(no notice): %v", err)
	}
	if len(gotRoles) != 2 || gotRoles[0] != "system" || gotRoles[1] != "user" {
		t.Fatalf("roles without notice = %v", gotRoles)
	}
}

// TestToolSummaryGateResults 验证前端工具行摘要能看出门禁拦截与变动字段。
func TestToolSummaryGateResults(t *testing.T) {
	path := `{"path":"linglong.yaml"}`

	blocked := "status: blocked\ngate: lost_field\nmessage: 缺少安装脚本\nhint: 保留原内容"
	if got := toolSummary("write_file", path, blocked); got != "linglong.yaml（门禁拦截：lost_field）" {
		t.Fatalf("blocked summary = %q", got)
	}

	ok := "status: ok\nchanged:\n- 构建脚本（builder_ui.script.build）：3 行 → 5 行\n- 版本（package.version）：1.0 → 1.1\nnote: 顶层 build 已重算"
	if got := toolSummary("write_file", path, ok); got != "linglong.yaml（构建脚本、版本）" {
		t.Fatalf("ok summary = %q", got)
	}

	noop := "status: noop\nmessage: 内容与磁盘一致"
	if got := toolSummary("write_file", path, noop); got != "linglong.yaml（无变化）" {
		t.Fatalf("noop summary = %q", got)
	}

	// 普通文件写入保持原摘要格式。
	if got := toolSummary("write_file", `{"path":"build.sh"}`, "已写入 build.sh（12 字节）"); got != "build.sh（12 字节）" {
		t.Fatalf("plain summary = %q", got)
	}
}

// TestEmitAIGateAndConfigWithoutApp 验证事件发射函数在测试环境（a.app 为 nil）下安全：
// 不 panic、即使写入门禁拦截也不会留下文件。
func TestEmitAIGateAndConfigWithoutApp(t *testing.T) {
	app := &App{} // 与其余单测一致：没有 Wails application 实例
	app.emitAIConfig("sess", []aiConfigChange{{Field: "package.version", Label: "版本", Step: 0, StateKey: "version", Op: "update"}})
	app.emitAIGate("sess", "lost_field", strings.Repeat("很长的原因", 50))

	proj := t.TempDir()
	// 缺少 version / package.name 等必需字段：G2 required_fields 拦截，不应落盘。
	app.toolWriteFile("sess", proj, "linglong.yaml", "package:\n  id: x\n")
	if _, err := os.Stat(filepath.Join(proj, "linglong.yaml")); !os.IsNotExist(err) {
		t.Fatalf("blocked write must not create file, stat err = %v", err)
	}
}
