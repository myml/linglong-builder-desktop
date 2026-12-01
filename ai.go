package main

// AI 错误分析支持：调用任意 OpenAI 兼容的 /v1/chat/completions 服务
// （DeepSeek / OpenAI / 通义兼容模式 / Ollama 等），把构建/导出失败日志
// 交给大模型分析并给出修复建议。配置保存在用户配置目录的 ai.json，
// 与 recent.json 同级；API Key 只写盘、不回传给前端。
//
// 协议层（SSE 流式、function calling、reasoning 思考内容、JSON 回退）
// 由 github.com/sashabaranov/go-openai 库处理，避免各家兼容差异。
// 本项目只负责：配置持久化、工具定义与执行、多轮工具循环、事件推送。
//
// 除了一问一答，还通过 function calling（tools）向模型暴露 5 个工具，
// 让它能自主迭代修复：
//   - read_file / list_files / write_file：在项目目录内读、列、写文件
//   - build / export：执行 ll-builder build / export，日志实时经 cmd:log
//     推送，同时完整结果回传给模型供其判断下一步
//
// 文本增量通过 ai:chunk 事件流式推送（payload: session, text），
// 推理思考内容通过 ai:reason 事件（payload: session, text）推送，
// 工具执行进度通过 ai:tool 事件推送（payload: session, name, summary）。

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sashabaranov/go-openai"
)

// aiChunkEvent 是 AI 分析文本的流式推送事件（payload: session, text）。
const aiChunkEvent = "ai:chunk"

// aiReasonEvent 是 AI 推理思考内容的流式推送事件（payload: session, text）。
const aiReasonEvent = "ai:reason"

// aiToolEvent 是 AI 执行工具的事件（payload: session, toolName, summary）。
const aiToolEvent = "ai:tool"

// aiToolStartEvent 是 AI 开始执行工具的事件（payload: session, toolName），
// 在工具真正跑起来之前推送：前端据此把界面切到对应步骤（构建/导出）并进入
// 「运行中」状态，随后 cmd:log 的实时输出就会显示在对应日志区。
const aiToolStartEvent = "ai:tool:start"

// aiOptionsEvent 是 AI 给用户的快捷选项（payload: session, []string）。
// 前端渲染成输入框上方的一排按钮，点一下就等于把该选项作为用户消息发出去。
const aiOptionsEvent = "ai:options"

// aiConfigEvent 是 AI 成功写入 linglong.yaml 后推送的表单字段变动事件
// （payload: session, changes）。changes 为 []aiConfigChange，前端据此切换到
// 对应步骤并定位被改字段。
const aiConfigEvent = "ai:config"

// aiGateEvent 是 AI 写 linglong.yaml 被门禁拦截时推送的事件
// （payload: session, gate, message），message 不超过 120 字。
const aiGateEvent = "ai:gate"

// aiConfigChange 是 ai:config 事件里的一项表单字段变动。
type aiConfigChange struct {
	Field    string `json:"field"`    // 规范 key，如 builder_ui.script.build
	Label    string `json:"label"`    // 中文标签，如 构建脚本
	Step     int    `json:"step"`     // 前端步骤号（0-based）
	StateKey string `json:"stateKey"` // 前端表单 state 键，如 buildScript
	Op       string `json:"op"`       // add / update / remove
}

// maxToolRounds 限制一次分析里模型连续调用工具的轮数，防止死循环。
// 真实修复可能要走多轮（读文件 → 改配置 → 重新构建 → 再看日志），留足余量。
const maxToolRounds = 12

// 传给模型的内容长度上限。
const (
	maxLogChars     = 20000 // 日志保留末尾 20000 字符（错误通常在尾部）
	maxYamlChars    = 6000  // linglong.yaml 上下文最多 6000 字符
	maxToolResult   = 12000 // 工具结果回传模型时最多保留的字符数
	maxToolFileRead = 65536 // read_file 单次读取上限（字节）
)

// AISettings 是持久化的 AI 服务配置。
type AISettings struct {
	BaseURL string `json:"baseURL"`
	APIKey  string `json:"apiKey"`
	Model   string `json:"model"`
}

// aiFilePathOverride 仅用于测试：把 AI 配置文件指到临时目录，
// 避免写入真实用户配置目录（与 recentFilePathOverride 同模式）。
var aiFilePathOverride string

// aiSettingsFile 返回 AI 配置文件路径（~/.config/linglong-builder-desktop/ai.json）。
func aiSettingsFile() string {
	if aiFilePathOverride != "" {
		return aiFilePathOverride
	}
	if dir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(dir, "linglong-builder-desktop", "ai.json")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".linglong-builder-desktop", "ai.json")
}

func loadAISettings() (AISettings, error) {
	var s AISettings
	data, err := os.ReadFile(aiSettingsFile())
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil // 未配置过：返回零值，由调用方提示用户填写
		}
		return s, err
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return s, err
	}
	return s, nil
}

func saveAISettingsToFile(s AISettings) error {
	if dir := filepath.Dir(aiSettingsFile()); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	// 配置文件含 API Key，权限收紧到仅当前用户可读写。
	return os.WriteFile(aiSettingsFile(), data, 0o600)
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// GetAISettings 返回已保存的 AI 配置。API Key 不回传，仅返回是否已配置
// （apiKeySet），避免前端/日志泄露密钥。
func (a *App) GetAISettings() (map[string]string, error) {
	s, err := loadAISettings()
	if err != nil {
		return nil, err
	}
	return map[string]string{
		"baseURL":   s.BaseURL,
		"model":     s.Model,
		"apiKeySet": boolStr(s.APIKey != ""),
	}, nil
}

// SaveAISettings 保存 AI 配置并返回保存后的配置视图（同样不回显 API Key）。
// apiKey 传空字符串表示保持已有密钥不变，便于前端「只改模型不改密钥」。
func (a *App) SaveAISettings(baseURL, apiKey, model string) (map[string]string, error) {
	baseURL = strings.TrimSpace(baseURL)
	model = strings.TrimSpace(model)
	if baseURL == "" {
		return nil, fmt.Errorf("base_url 不能为空")
	}
	if model == "" {
		return nil, fmt.Errorf("模型名称不能为空")
	}
	cur, err := loadAISettings()
	if err != nil {
		return nil, err
	}
	next := cur
	next.BaseURL = baseURL
	next.Model = model
	if key := strings.TrimSpace(apiKey); key != "" {
		next.APIKey = key
	}
	if err := saveAISettingsToFile(next); err != nil {
		return nil, err
	}
	return map[string]string{
		"baseURL":   next.BaseURL,
		"model":     next.Model,
		"apiKeySet": boolStr(next.APIKey != ""),
	}, nil
}

// chatBaseURL 把用户填写的 base_url 归一化为 go-openai 客户端使用的
// 「.../v1」基底（库会自动拼接 /chat/completions）。兼容三种常见写法：
//   - 完整地址（.../chat/completions）：剥掉 /chat/completions
//   - 以 /v1 结尾（OpenAI / Ollama / 通义兼容模式）：原样使用
//   - 裸域名（如 https://api.deepseek.com）：追加 /v1
func chatBaseURL(base string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	base = strings.TrimSuffix(base, "/chat/completions")
	if strings.HasSuffix(base, "/v1") {
		return base
	}
	return base + "/v1"
}

// aiClient 构造 go-openai 客户端。流式场景不设整体超时，
// 由每次请求的 context 控制（见 streamChatOnce / TestAIConnection）。
func (a *App) aiClient(settings AISettings) *openai.Client {
	cfg := openai.DefaultConfig(settings.APIKey)
	cfg.BaseURL = chatBaseURL(settings.BaseURL)
	// 流式场景不设整体超时，由每次请求的 context 控制（见 streamChatOnce）。
	cfg.HTTPClient = &http.Client{Timeout: 0}
	return openai.NewClientWithConfig(cfg)
}

// httpErrorFriendly 把常见 HTTP 状态码翻译成对用户友好的中文提示。
func httpErrorFriendly(status int, body string) string {
	body = strings.TrimSpace(body)
	if len(body) > 300 {
		body = body[:300] + "…"
	}
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Sprintf("API Key 无效或没有权限（HTTP %d），请检查 API Key。%s", status, body)
	case http.StatusNotFound:
		return fmt.Sprintf("接口地址不正确（HTTP 404），请检查 base_url 是否填完整。%s", body)
	case http.StatusTooManyRequests:
		return fmt.Sprintf("请求过于频繁（HTTP 429），请稍后再试。%s", body)
	case http.StatusRequestTimeout, http.StatusGatewayTimeout:
		return fmt.Sprintf("AI 服务响应超时（HTTP %d），请稍后重试或换用更小的日志。", status)
	default:
		return fmt.Sprintf("AI 服务返回错误（HTTP %d）：%s", status, body)
	}
}

// aiErrText 把 go-openai 返回的错误翻译成对用户友好的文本。
func aiErrText(err error) string {
	var apiErr *openai.APIError
	if errors.As(err, &apiErr) {
		return httpErrorFriendly(apiErr.HTTPStatusCode, apiErr.Message)
	}
	var reqErr *openai.RequestError
	if errors.As(err, &reqErr) {
		return "连接 AI 服务失败：" + reqErr.Error()
	}
	return err.Error()
}

// parsedToolCall 一次工具调用（参数已按流式分片累积拼接）。
type parsedToolCall struct {
	ID        string
	Name      string
	Arguments string
}

// chatRoundResult 一轮 chat/completions 请求的解析结果。
type chatRoundResult struct {
	Text         string
	Reasoning    string
	ToolCalls    []parsedToolCall
	FinishReason string
}

// toolCallsFromMessage 把（非流式）响应消息里的工具调用转成内部表示。
func toolCallsFromMessage(tcs []openai.ToolCall) []parsedToolCall {
	out := make([]parsedToolCall, 0, len(tcs))
	for _, tc := range tcs {
		out = append(out, parsedToolCall{
			ID:        tc.ID,
			Name:      tc.Function.Name,
			Arguments: strings.TrimSpace(tc.Function.Arguments),
		})
	}
	return out
}

// chatOnceNonStream 回退路径：个别服务端忽略 stream:true 直接返回 JSON，
// 用非流式接口一次拿全结果，整段作为单块推给前端。
func (a *App) chatOnceNonStream(client *openai.Client, ctx context.Context, session string, req openai.ChatCompletionRequest) (chatRoundResult, error) {
	req.Stream = false
	resp, err := client.CreateChatCompletion(ctx, req)
	if err != nil {
		return chatRoundResult{}, fmt.Errorf("%s", aiErrText(err))
	}
	if len(resp.Choices) == 0 {
		return chatRoundResult{}, fmt.Errorf("AI 服务返回了空内容")
	}
	msg := resp.Choices[0].Message
	var res chatRoundResult
	res.Text = msg.Content
	res.Reasoning = msg.ReasoningContent
	res.ToolCalls = toolCallsFromMessage(msg.ToolCalls)
	res.FinishReason = "stop"
	if res.Text != "" && a.app != nil {
		a.app.Event.Emit(aiChunkEvent, session, res.Text)
	}
	if res.Reasoning != "" && a.app != nil {
		a.app.Event.Emit(aiReasonEvent, session, res.Reasoning)
	}
	return res, nil
}

// streamChatOnce 发起一次带工具的流式请求，边接收边把文本/思考内容增量
// 推给前端（ai:chunk / ai:reason），返回本轮解析结果（文本 + 工具调用）。
func (a *App) streamChatOnce(settings AISettings, session string, messages []openai.ChatCompletionMessage, tools []openai.Tool) (chatRoundResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()
	client := a.aiClient(settings)

	req := openai.ChatCompletionRequest{
		Model:       settings.Model,
		Messages:    messages,
		Temperature: 0.3,
		Tools:       tools,
	}
	stream, err := client.CreateChatCompletionStream(ctx, req)
	if err != nil {
		return chatRoundResult{}, fmt.Errorf("%s", aiErrText(err))
	}
	defer stream.Close()

	var res chatRoundResult
	acc := map[int]*parsedToolCall{}
	var order []int
	first := true
	for {
		chunk, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if first {
				// 服务端没有按 SSE 流式返回（常见于忽略 stream:true 的兼容层），
				// 关闭流并回退为非流式一次请求。
				return a.chatOnceNonStream(client, ctx, session, req)
			}
			return res, fmt.Errorf("%s", aiErrText(err))
		}
		first = false
		if len(chunk.Choices) == 0 {
			continue
		}
		ch := chunk.Choices[0]
		if t := ch.Delta.Content; t != "" {
			res.Text += t
			if a.app != nil {
				a.app.Event.Emit(aiChunkEvent, session, t)
			}
		}
		if r := ch.Delta.ReasoningContent; r != "" {
			res.Reasoning += r
			if a.app != nil {
				a.app.Event.Emit(aiReasonEvent, session, r)
			}
		}
		for _, tc := range ch.Delta.ToolCalls {
			idx := 0
			if tc.Index != nil {
				idx = *tc.Index
			}
			entry := acc[idx]
			if entry == nil {
				entry = &parsedToolCall{}
				acc[idx] = entry
				order = append(order, idx)
			}
			if tc.ID != "" {
				entry.ID = tc.ID
			}
			if tc.Function.Name != "" {
				entry.Name = tc.Function.Name
			}
			entry.Arguments += tc.Function.Arguments
		}
		if ch.FinishReason != "" {
			res.FinishReason = string(ch.FinishReason)
		}
	}
	for _, idx := range order {
		tc := acc[idx]
		tc.Arguments = strings.TrimSpace(tc.Arguments)
		res.ToolCalls = append(res.ToolCalls, *tc)
	}
	if res.Text == "" && len(res.ToolCalls) == 0 {
		// 流式读不到内容：可能是服务端忽略了 stream:true、直接返回了普通 JSON
		// （流式解析器会把非 SSE 内容当成空消息）。回退为非流式请求再试一次，
		// 仍为空才报错。
		fallback, err := a.chatOnceNonStream(client, ctx, session, req)
		if err != nil {
			return chatRoundResult{}, err
		}
		if fallback.Text != "" || len(fallback.ToolCalls) != 0 {
			return fallback, nil
		}
		if fallback.Reasoning != "" {
			return fallback, fmt.Errorf("AI 服务只返回了思考过程而没有结论，请重试")
		}
		return fallback, fmt.Errorf("AI 服务返回了空内容")
	}
	return res, nil
}

// truncateTail 截断为字符串末尾最多 max 个字符，开头加一行说明。
// 按 rune 截断，避免把多字节字符从中间切开。
func truncateTail(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return "[已截断较早输出]\n" + string(r[len(r)-max:])
}

// truncateHead 截断为字符串开头最多 max 个字符，末尾加一行说明。
func truncateHead(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "\n[已截断，省略 " + fmt.Sprint(len(r)-max) + " 字符]"
}

// ---------- 工具定义与执行 ----------

// 试运行（run 工具）的等待时长约束：默认 10 秒，允许 5-30 秒。
const (
	runToolDefaultSeconds = 10
	runToolMinSeconds     = 5
	runToolMaxSeconds     = 30
	runToolLogLines       = 60
)

// aiToolDefs 返回暴露给模型的 function calling 工具定义（OpenAI 格式）。
func aiToolDefs() []openai.Tool {
	tool := func(name, desc string, props map[string]any, required []string) openai.Tool {
		return openai.Tool{
			Type: openai.ToolTypeFunction,
			Function: &openai.FunctionDefinition{
				Name:        name,
				Description: desc,
				Parameters: map[string]any{
					"type":       "object",
					"properties": props,
					"required":   required,
				},
			},
		}
	}
	str := func(desc string) map[string]any {
		return map[string]any{"type": "string", "description": desc}
	}
	boolean := func(desc string) map[string]any {
		return map[string]any{"type": "boolean", "description": desc}
	}
	return []openai.Tool{
		tool("read_file", "读取项目目录内文本文件的内容（如 linglong.yaml、build.sh）。", map[string]any{
			"path": str("相对项目目录的文件路径"),
		}, []string{"path"}),
		tool("list_files", "列出项目目录下某个子目录的一级条目（目录/文件）。", map[string]any{
			"path": str("相对项目目录的目录路径；留空表示项目根目录"),
		}, nil),
		tool("write_file", "把内容写入项目目录内的文件（覆盖同名文件，用于修复配置）。", map[string]any{
			"path":    str("相对项目目录的文件路径"),
			"content": str("要写入的完整文件内容"),
		}, []string{"path", "content"}),
		tool("build", "在项目目录执行 ll-builder build -f linglong.yaml，返回完整构建日志。", map[string]any{
			"debug": boolean("是否注入调试环境变量（可选，默认 false）"),
		}, nil),
		tool("export", "在项目目录执行 ll-builder export -f linglong.yaml，返回完整导出日志。", map[string]any{
			"debug": boolean("是否注入调试环境变量（可选，默认 false）"),
		}, nil),
		tool("run", "试运行应用（ll-builder run）：等 seconds 秒后把这段时间的运行日志返回给你，"+
			"应用进程保持运行、不会被结束。用来验证「应用能否正常启动」；只想验证构建用 build。"+
			"如果日志里出现启动错误（缺命令、缺动态库等），据此修改 linglong.yaml。"+
			"注意：应用会一直跑，需要结束它时调用 stop。", map[string]any{
			"seconds": map[string]any{
				"type":        "integer",
				"description": "等待多少秒后把日志返回（默认 10，范围 5-30）",
			},
			"debug": boolean("是否注入调试环境变量（可选，默认 false）"),
		}, nil),
		tool("stop", "停止当前正在试运行的应用（结束 ll-builder run 及其容器进程）。", nil, nil),
		tool("suggest", "顺手给用户附几个快捷选项按钮（点一下等于用户发这句话，点不点都行）。"+
			"需要用户确认或选择时给出：1-4 个，每个不超过 12 个字。正文照常回答，不要催用户点按钮。", map[string]any{
			"options": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string"},
				"description": "1-4 个简短选项，如 [\"继续\", \"先看看日志\", \"改用方案 B\"]",
			},
		}, []string{"options"}),
	}
}

// projectPath 把模型给的相对路径锁定在项目目录 dir 内：拒绝绝对路径、.. 逃逸
// 与盘符前缀。注意：这是词法校验，不防御项目内的符号链接指向外部。
func projectPath(dir, p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return filepath.Clean(dir), nil
	}
	if filepath.IsAbs(p) || strings.HasPrefix(p, "~") || strings.HasPrefix(p, "/") {
		return "", fmt.Errorf("路径必须是相对项目目录的相对路径：%q", p)
	}
	if len(p) >= 2 && p[1] == ':' && ((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z')) {
		return "", fmt.Errorf("路径必须是相对项目目录的相对路径：%q", p)
	}
	full := filepath.Clean(filepath.Join(dir, filepath.FromSlash(p)))
	rel, err := filepath.Rel(dir, full)
	if err != nil {
		return "", err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("路径超出项目目录：%q", p)
	}
	return full, nil
}

func (a *App) toolReadFile(dir, p string) string {
	full, err := projectPath(dir, p)
	if err != nil {
		return "错误：" + err.Error()
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return fmt.Sprintf("错误：无法读取 %s：%v", p, err)
	}
	return truncateHead(string(data), maxToolFileRead)
}

func (a *App) toolListFiles(dir, p string) string {
	full, err := projectPath(dir, p)
	if err != nil {
		return "错误：" + err.Error()
	}
	entries, err := os.ReadDir(full)
	if err != nil {
		return fmt.Sprintf("错误：无法列出 %s：%v", p, err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "目录 %s 共 %d 项：\n", p, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			fmt.Fprintf(&b, "[目录] %s/\n", e.Name())
		} else {
			fmt.Fprintf(&b, "[文件] %s\n", e.Name())
		}
	}
	return b.String()
}

// toolWriteFile 把内容写入项目目录内的文件（session 用于推送 ai:config / ai:gate）。
//
// 写 linglong.yaml 时先走 evaluateYAMLWrite 的语义 diff + 门禁（G1–G7）：
// 拦截时返回 status: blocked 并发 ai:gate；成功时按 builder_ui 归一化后落盘，
// 并把字段变动以 ai:config 推给前端（返回文本与事件复用同一份 diff）。
// 其它普通文件保持原来的写入行为，不参与 linglong.yaml 门禁。
func (a *App) toolWriteFile(session, dir, p, content string) string {
	full, err := projectPath(dir, p)
	if err != nil {
		return "错误：" + err.Error()
	}

	if isProjectYAMLPath(p) {
		oldContent := ""
		oldExists := false
		if data, err := os.ReadFile(full); err == nil {
			oldContent, oldExists = string(data), true
		} else if !os.IsNotExist(err) {
			return fmt.Sprintf("错误：无法读取现有的 %s：%v", p, err)
		}

		result := evaluateYAMLWrite(oldExists, oldContent, content)
		switch result.Status {
		case "blocked":
			a.emitAIGate(session, result.Gate, result.Message)
			return formatYAMLWriteResult(result)
		case "noop":
			return formatYAMLWriteResult(result)
		}

		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return fmt.Sprintf("错误：无法创建目录：%v", err)
		}
		if err := os.WriteFile(full, []byte(result.Content), 0o644); err != nil {
			return fmt.Sprintf("错误：无法写入 %s：%v", p, err)
		}
		a.emitAIConfig(session, configChanges(result.Diffs))
		return formatYAMLWriteResult(result)
	}

	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return fmt.Sprintf("错误：无法创建目录：%v", err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		return fmt.Sprintf("错误：无法写入 %s：%v", p, err)
	}
	return fmt.Sprintf("已写入 %s（%d 字节）", p, len(content))
}

// formatYAMLWriteResult 把门禁结果转成契约规定的工具返回文本：
//   - ok：status / changed（label（规范 key）：旧→新）/ note
//   - blocked：status / gate / message / hint
//   - noop：status / message
func formatYAMLWriteResult(r yamlWriteResult) string {
	switch r.Status {
	case "blocked":
		var b strings.Builder
		b.WriteString("status: blocked\n")
		b.WriteString("gate: " + r.Gate + "\n")
		b.WriteString("message: " + singleLine(r.Message) + "\n")
		b.WriteString("hint: " + singleLine(r.Hint))
		return b.String()
	case "noop":
		return "status: noop\nmessage: " + singleLine(r.Message)
	default:
		var b strings.Builder
		b.WriteString("status: ok\nchanged:")
		for _, d := range r.Diffs {
			b.WriteString("\n- " + d.Field.Label + "（" + d.Field.Key + "）：" + d.Before + " → " + d.After)
		}
		if len(r.Diffs) == 0 {
			b.WriteString("\n- （仅重算派生字段 build，表单字段无变化）")
		}
		if r.Note != "" {
			b.WriteString("\nnote: " + r.Note)
		}
		return b.String()
	}
}

// configChanges 把 diff 结果转成 ai:config 的 payload 条目。
func configChanges(diffs []configDiff) []aiConfigChange {
	changes := make([]aiConfigChange, 0, len(diffs))
	for _, d := range diffs {
		changes = append(changes, aiConfigChange{
			Field:    d.Field.Key,
			Label:    d.Field.Label,
			Step:     d.Field.Step,
			StateKey: d.Field.StateKey,
			Op:       d.Op,
		})
	}
	return changes
}

// emitAIConfig 推送成功写盘后的字段变动；测试用 &App{}（a.app 为 nil）时不发事件。
func (a *App) emitAIConfig(session string, changes []aiConfigChange) {
	if a.app == nil {
		return
	}
	a.app.Event.Emit(aiConfigEvent, session, changes)
}

// emitAIGate 推送门禁拦截事件；message 截断到 120 字以内。
func (a *App) emitAIGate(session, gate, message string) {
	if a.app == nil {
		return
	}
	message = singleLine(message)
	a.app.Event.Emit(aiGateEvent, session, gate, truncateRunes(message, 120))
}

// truncateRunes 按 rune 截断，超出时用省略号结尾（事件 payload 用）。
func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max == 1 {
		return "…"
	}
	return string(r[:max-1]) + "…"
}

// singleLine 把多行文本压成一行：工具返回的 message:/hint: 必须是单行，
// 否则模型看到的 gate / message / hint 结构会被换行打断。
func singleLine(s string) string {
	s = strings.ReplaceAll(strings.TrimSpace(s), "\r\n", "\n")
	return strings.ReplaceAll(s, "\n", " ")
}

// toolRun 启动一次「试运行」（ll-builder run）：等待 seconds 秒后，把这段时间的
// 运行日志返回给模型，**应用进程保持运行不结束**——用户可以在界面上继续操作，
// 需要结束时调用 stop 工具（或再点「停止运行」）。这样模型既能看到启动日志，
// 又不会被常驻的 GUI 进程挡住整轮对话。
func (a *App) toolRun(dir string, seconds int, debug bool) string {
	if seconds == 0 {
		seconds = runToolDefaultSeconds
	}
	if seconds < runToolMinSeconds {
		seconds = runToolMinSeconds
	}
	if seconds > runToolMaxSeconds {
		seconds = runToolMaxSeconds
	}
	if cur := a.currentRun(); cur != nil {
		return toolResultWithStatus("running", 0, "应用还在运行（上一次 run 没有退出），请先调用 stop 结束它再重新 run。", "")
	}
	// 清理上次异常退出残留的 ll-builder run / ll-box 进程，避免容器越堆越多。
	a.sweepRunProcesses(dir)
	cmd, err := a.builderCommand("run", dir, debug, "run", "linglong.yaml")
	if err != nil {
		return toolResultWithStatus("error", -1, "无法执行 ll-builder run："+err.Error(), "")
	}
	cs, err := a.startCommandStream("run", cmd.dir, debugEnv(debug), cmd.name, cmd.args...)
	if err != nil {
		return toolResultWithStatus("error", -1, "无法执行 ll-builder run："+err.Error(), "")
	}
	a.setRunProc(cs, dir, cmd.unit)
	startedAt := time.Now()

	// 进程退出（用户关窗口、启动失败、被 stop）时通知前端复位「运行中」状态。
	go func() {
		code := cs.exitCode()
		stopped := a.runWasStopped()
		a.clearRunProc(cs)
		msg := ""
		if stopped {
			msg = "已停止"
		}
		if a.app != nil {
			a.app.Event.Emit(runExitEvent, code, msg)
		}
	}()

	// 进程自己退出就立刻返回（不白等满 seconds）；只有一直没退出才等到秒数上限。
	select {
	case <-cs.exited:
		elapsed := time.Since(startedAt).Seconds()
		code := cs.exitCode()
		logText := promptTail(cs.buf.string(), runToolLogLines)
		switch {
		case a.runWasStopped():
			return toolResultWithStatus("stopped", 0,
				fmt.Sprintf("应用已被 stop 停止（运行了 %.1f 秒），不是启动失败，也不是自行退出。", elapsed), logText)
		case code == 0:
			return toolResultWithStatus("exited", 0,
				fmt.Sprintf("应用自行退出了（运行 %.1f 秒后退出，退出码 0）。注意：它不是仍在运行。", elapsed), logText)
		default:
			return toolResultWithStatus("exited", code,
				fmt.Sprintf("应用启动后异常退出（仅运行 %.1f 秒就退出，退出码 %d，常见原因是 command 指向的可执行文件不存在或启动即崩溃，详见日志）。", elapsed, code), logText)
		}
	case <-time.After(time.Duration(seconds) * time.Second):
		return toolResultWithStatus("running", 0,
			fmt.Sprintf("应用没有退出，仍在运行（已观察 %d 秒）。exit_code 为 0 只表示这段时间没有报错，"+
				"**不代表应用已经退出**；应用进程会一直保持运行，界面此时处于「运行中」状态。"+
				"如果需要结束它，调用 stop 工具。", seconds),
			promptTail(cs.buf.string(), runToolLogLines))
	}
}

// toolSuggest 把 AI 给的选项推给前端，渲染成输入框上方的一排按钮。
// 点击某个按钮等价于用户发送这个选项文本。
func (a *App) toolSuggest(session string, options []string) string {
	cleaned := make([]string, 0, len(options))
	seen := map[string]bool{}
	for _, o := range options {
		o = strings.TrimSpace(o)
		if o == "" || seen[o] {
			continue
		}
		seen[o] = true
		cleaned = append(cleaned, o)
		if len(cleaned) == maxSuggestOptions {
			break
		}
	}
	if len(cleaned) == 0 {
		return toolResult(1, "suggest 失败：options 为空，请给出 1-4 个简短选项", "")
	}
	if a.app != nil {
		a.app.Event.Emit(aiOptionsEvent, session, cleaned)
	}
	return toolResult(0, "已附上快捷选项："+strings.Join(cleaned, " / "), "")
}

// maxSuggestOptions 是最多展示的快捷选项个数。
const maxSuggestOptions = 4

// toolResult 构造给模型看的工具结果：先给状态码与一句结论（message），再附原始日志。
// 模型只需要判断 message/exit_code 就能知道成败，日志用于定位细节。
func toolResult(exitCode int, message, logText string) string {
	return toolResultWithStatus("", exitCode, message, logText)
}

// toolResultWithStatus 与 toolResult 相同，但额外输出一行 status。
// run 工具必须带 status：exit_code=0 有两种完全相反的含义——「应用还在运行」和
// 「应用正常退出」，只靠退出码会把「没退出」误读成「已退出」。
func toolResultWithStatus(status string, exitCode int, message, logText string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "exit_code: %d\n", exitCode)
	if status != "" {
		fmt.Fprintf(&b, "status: %s\n", status)
	}
	fmt.Fprintf(&b, "message: %s\n", message)
	if strings.TrimSpace(logText) != "" {
		b.WriteString("\n--- 日志 ---\n")
		b.WriteString(logText)
	}
	return b.String()
}

// promptTail 取文本最后 n 行（给模型看运行日志用）。
func promptTail(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// runToolCommand 执行一条构建/导出命令，返回完整日志与退出码。
// 普通桌面直接调用 ll-builder；玲珑容器内经 systemd-run 交给宿主执行。
func (a *App) runToolCommand(logType, dir string, debug bool, sub string, extra ...string) (string, int) {
	cmd, err := a.builderCommand(logType, dir, debug, sub, "linglong.yaml", extra...)
	if err != nil {
		return "无法执行 " + sub + "：" + err.Error(), -1
	}
	cs, err := a.startCommandStream(logType, cmd.dir, debugEnv(debug), cmd.name, cmd.args...)
	if err != nil {
		return "无法执行 " + sub + "：" + err.Error(), -1
	}
	_ = cs.wait()
	return cs.buf.string(), cs.exitCode()
}

// toolBuild 在项目目录执行 ll-builder build，输出经 cmd:log（build）实时推送，
// 与「源码与构建」步骤的构建按钮行为一致，返回「状态码 + 结论 + 完整日志」。
func (a *App) toolBuild(dir string, debug bool) string {
	out, code := a.runToolCommand("build", dir, debug, "build")
	if code == 0 {
		return toolResult(0, "构建成功", out)
	}
	return toolResult(code, "构建失败，详见日志", out)
}

// toolExport 在项目目录执行 ll-builder export，输出经 cmd:log（export）实时推送。
func (a *App) toolExport(dir string, debug bool) string {
	out, code := a.runToolCommand("export", dir, debug, "export")
	if code != 0 {
		return toolResult(code, "导出失败，详见日志", out)
	}
	if artifact := newestArtifact(dir); artifact != "" {
		return toolResult(0, "导出成功，产物："+artifact, out)
	}
	return toolResult(0, "导出成功", out)
}

// newestArtifact 返回项目目录里最新的导出产物文件名（.uab / .layer）。
// 导出日志本身不打印产物名，所以直接看目录里最新生成的那个文件。
func newestArtifact(dir string) string {
	type candidate struct {
		name string
		mod  time.Time
	}
	var best candidate
	for _, pattern := range []string{"*.uab", "*.layer"} {
		matches, err := filepath.Glob(filepath.Join(dir, pattern))
		if err != nil {
			continue
		}
		for _, m := range matches {
			st, err := os.Stat(m)
			if err != nil {
				continue
			}
			if st.ModTime().After(best.mod) {
				best = candidate{name: filepath.Base(m), mod: st.ModTime()}
			}
		}
	}
	return best.name
}

// debugEnv 返回调试模式注入 ll-builder 的环境变量。
func debugEnv(debug bool) []string {
	if !debug {
		return nil
	}
	return []string{
		"LINYAPS_BACKTRACE=true",
		"LINYAPS_LOG_LEVEL=DEBUG",
	}
}

// executeToolForAI 执行模型请求的一个工具调用，返回要回传给模型的文本结果。
// 工具自身的失败不当作整体失败：错误信息作为结果返回，模型可以据此调整。
func (a *App) executeToolForAI(session, dir, name, argsJSON string) string {
	var args struct {
		Path    string   `json:"path"`
		Content string   `json:"content"`
		Debug   bool     `json:"debug"`
		Seconds int      `json:"seconds"`
		Options []string `json:"options"`
	}
	_ = json.Unmarshal([]byte(argsJSON), &args) // 参数非法时按零值处理，由工具校验兜底

	switch name {
	case "read_file":
		if strings.TrimSpace(args.Path) == "" {
			return "错误：read_file 缺少 path 参数"
		}
		return a.toolReadFile(dir, args.Path)
	case "list_files":
		return a.toolListFiles(dir, args.Path)
	case "write_file":
		if strings.TrimSpace(args.Path) == "" {
			return "错误：write_file 缺少 path 参数"
		}
		return a.toolWriteFile(session, dir, args.Path, args.Content)
	case "build":
		a.StopRun() // ll-builder build 与运行中的容器共用缓存，先停掉在跑的应用
		return a.toolBuild(dir, args.Debug)
	case "export":
		a.StopRun() // 同上：导出前先停掉在跑的应用
		return a.toolExport(dir, args.Debug)
	case "run":
		return a.toolRun(dir, args.Seconds, args.Debug)
	case "suggest":
		return a.toolSuggest(session, args.Options)
	case "stop":
		if a.currentRun() == nil {
			return toolResultWithStatus("not_running", 0, "当前没有正在运行的应用（可能已自行退出或被停止）。", "")
		}
		if err := a.StopRun(); err != nil {
			return toolResult(-1, "停止失败："+err.Error(), "")
		}
		return toolResultWithStatus("stopped", 0, "已停止运行。", "")
	default:
		return fmt.Sprintf("错误：未知工具 %q", name)
	}
}

// toolSummary 生成工具执行进度的短摘要（用于 ai:tool 事件）：只说明「做了什么、
// 哪个文件、成功与否」，不携带文件内容——完整结果已经回传给模型，前端不需要。
func toolSummary(name, argsJSON, result string) string {
	var args struct {
		Path string `json:"path"`
	}
	_ = json.Unmarshal([]byte(argsJSON), &args)
	path := strings.TrimSpace(args.Path)
	if path == "" {
		path = "."
	}
	failed := strings.HasPrefix(result, "错误") || strings.Contains(result, "[执行失败]")

	switch name {
	case "read_file":
		return path
	case "write_file":
		if isProjectYAMLPath(path) {
			// linglong.yaml 的门禁结果有固定格式：成功时摘要带上变动字段的 label，
			// 让前端的工具行能直接看到「改了哪些表单字段」。
			switch {
			case strings.HasPrefix(result, "status: blocked"):
				if gate := resultField(result, "gate"); gate != "" {
					return path + "（门禁拦截：" + gate + "）"
				}
				return path + "（门禁拦截）"
			case strings.HasPrefix(result, "status: noop"):
				return path + "（无变化）"
			case strings.HasPrefix(result, "status: ok"):
				labels := changedLabels(result)
				if len(labels) == 0 {
					return path + "（仅重算派生字段）"
				}
				return path + "（" + strings.Join(labels, "、") + "）"
			}
		}
		if failed {
			return path + "（写入失败）"
		}
		// 普通文件：toolWriteFile 返回「已写入 xxx（N 字节）」，只留文件与大小。
		return strings.TrimPrefix(result, "已写入 ")
	case "list_files":
		if failed {
			return path + "（列出失败）"
		}
		if i := strings.Index(result, "共 "); i >= 0 {
			cnt := result[i+len("共 "):]
			if j := strings.Index(cnt, " 项"); j > 0 {
				return path + "（" + cnt[:j] + " 项）"
			}
		}
		return path
	case "suggest":
		// 工具行只显示「展示了哪些选项」，提示模型结束本轮的那句话不展示。
		msg := toolMessage(result)
		if i := strings.Index(msg, "。"); i > 0 {
			msg = msg[:i]
		}
		return msg
	case "build", "export", "run", "stop":
		return toolMessage(result)
	}
	return name
}

// resultField 取出工具返回文本里「name: value」行的值（如 blocked 的 gate）。
func resultField(result, name string) string {
	prefix := name + ": "
	for _, line := range strings.Split(result, "\n") {
		if strings.HasPrefix(line, prefix) {
			return strings.TrimPrefix(line, prefix)
		}
	}
	return ""
}

// changedLabels 从 status: ok 的返回文本里提取变动字段的 label
// （changed: 之后的「- label（规范 key）：…」行），用于 ai:tool 摘要。
func changedLabels(result string) []string {
	labels := make([]string, 0, 4)
	inChanged := false
	for _, line := range strings.Split(result, "\n") {
		if line == "changed:" {
			inChanged = true
			continue
		}
		if !inChanged {
			continue
		}
		if !strings.HasPrefix(line, "- ") {
			break
		}
		item := strings.TrimPrefix(line, "- ")
		if i := strings.Index(item, "（"); i > 0 {
			item = item[:i]
		}
		if item != "" && !strings.HasPrefix(item, "（") {
			labels = append(labels, item)
		}
	}
	return labels
}

// toolMessage 取出 toolResult 里的 message 行（ai:tool 事件与前端状态判断用）。
func toolMessage(result string) string {
	for _, line := range strings.Split(result, "\n") {
		if strings.HasPrefix(line, "message: ") {
			return strings.TrimPrefix(line, "message: ")
		}
	}
	return "完成"
}

// analyzeLoop 运行「请求 → 解析 → 执行工具 → 回传结果 → 再请求」的循环，
// 直到模型给出最终文本或达到 maxToolRounds 轮。仅返回结论轮（不带工具调用）
// 的文本：各工具轮里的过程旁白已经实时流式推给前端，不应混进最终答案。
//
// 最后一轮不再提供工具：即使模型修了一路仍没收敛，也强制它直接输出
// 结论（否则会一直调用工具直到上限然后报错，用户拿不到任何答案）。
func (a *App) analyzeLoop(settings AISettings, session, dir string, messages []openai.ChatCompletionMessage) (string, error) {
	tools := aiToolDefs()
	for round := 0; round < maxToolRounds; round++ {
		roundTools := tools
		if round == maxToolRounds-1 {
			roundTools = nil // 最后通牒：不许再用工具，直接给结论
		}
		res, err := a.streamChatOnce(settings, session, messages, roundTools)
		if err != nil {
			return "", err
		}
		if len(res.ToolCalls) == 0 {
			return res.Text, nil
		}

		// 协议要求：assistant 消息（原样带回 tool_calls）必须先于各条工具
		// 结果消息（role: tool），否则部分服务端会报错或行为异常。
		assistant := openai.ChatCompletionMessage{
			Role:      openai.ChatMessageRoleAssistant,
			Content:   res.Text,
			ToolCalls: make([]openai.ToolCall, 0, len(res.ToolCalls)),
		}
		toolMsgs := make([]openai.ChatCompletionMessage, 0, len(res.ToolCalls))
		for _, tc := range res.ToolCalls {
			if tc.ID == "" {
				return "", fmt.Errorf("AI 返回了缺少 id 的工具调用（%s），已停止", tc.Name)
			}
			assistant.ToolCalls = append(assistant.ToolCalls, openai.ToolCall{
				ID:   tc.ID,
				Type: openai.ToolTypeFunction,
				Function: openai.FunctionCall{
					Name:      tc.Name,
					Arguments: tc.Arguments,
				},
			})
			if a.app != nil {
				a.app.Event.Emit(aiToolStartEvent, session, tc.Name)
			}
			result := truncateTail(a.executeToolForAI(session, dir, tc.Name, tc.Arguments), maxToolResult)
			toolMsgs = append(toolMsgs, openai.ChatCompletionMessage{
				Role:       openai.ChatMessageRoleTool,
				Content:    result,
				ToolCallID: tc.ID,
			})
			if a.app != nil {
				a.app.Event.Emit(aiToolEvent, session, tc.Name, toolSummary(tc.Name, tc.Arguments, result))
			}
		}
		messages = append(messages, assistant)
		messages = append(messages, toolMsgs...)
	}
	return "", fmt.Errorf("AI 连续调用工具超过 %d 轮仍未给出结论，已停止（避免无限循环）", maxToolRounds)
}

// AIChatMessage 是 AI 对话侧边栏里的一轮消息（role: user / assistant）。
type AIChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// 对话助手（右侧边栏）的系统提示词：比错误分析更宽松，是持续对话，
// 同样允许调用工具直接查看/修改项目并执行构建导出。
//
//go:embed prompts/chat.md
var aiChatSystemPrompt string

// AIChat 在项目目录上做多轮对话：history 为此前的 user / assistant 消息，
// 模型可调用工具读取/修改项目文件、执行构建导出。文本增量、思考内容、
// 工具进度分别通过 ai:chunk / ai:reason / ai:tool 事件（携带 session）
// 实时推送给前端，方法返回本轮最终回复文本。
//
// kind / log 为最近一次构建或导出输出（可为空），作为对话上下文的一部分；
// yamlContent 为当前表单生成的 linglong.yaml，profile 为构建脚本与环境。
// notice 非空时（前端发消息前已自动保存表单），会在系统上下文之后、history
// 之前插入一条 role=system 的系统通知，让模型知道当前表单已落盘。
func (a *App) AIChat(session, dir, yamlContent, profile, kind, log, notice string, history []AIChatMessage) (string, error) {
	s, err := loadAISettings()
	if err != nil {
		return "", err
	}
	if s.BaseURL == "" || s.Model == "" {
		return "", fmt.Errorf("尚未配置 AI 服务：请先在「AI 服务设置」里填写 base_url 与模型名称")
	}
	if strings.TrimSpace(dir) == "" {
		return "", fmt.Errorf("尚未打开项目：打开项目后才能与 AI 对话")
	}
	dir, err = expandHome(dir)
	if err != nil {
		return "", err
	}

	var b strings.Builder
	b.WriteString(aiChatSystemPrompt)
	b.WriteString("\n\n当前项目上下文：\n- 项目目录：" + dir + "\n")
	if strings.TrimSpace(yamlContent) != "" {
		b.WriteString("\n当前 linglong.yaml（由表单生成，可能尚未写入项目目录）：\n```yaml\n")
		b.WriteString(truncateTail(yamlContent, maxYamlChars))
		b.WriteString("\n```\n")
	}
	if strings.TrimSpace(profile) != "" {
		b.WriteString("\n构建脚本与环境变量：\n```\n")
		b.WriteString(truncateTail(profile, maxYamlChars))
		b.WriteString("\n```\n")
	}
	if strings.TrimSpace(log) != "" {
		stage := "构建/导出"
		switch kind {
		case "build":
			stage = "构建"
		case "export":
			stage = "导出"
		}
		b.WriteString("\n最近一次 " + stage + " 输出（末尾通常是错误，也可能没有错误）：\n```\n")
		b.WriteString(truncateTail(log, maxLogChars))
		b.WriteString("\n```\n")
	}

	messages, err := chatMessages(b.String(), notice, history)
	if err != nil {
		return "", err
	}
	return a.analyzeLoop(s, session, dir, messages)
}

// chatMessages 组装一次对话请求的消息列表：
//  1. system：系统提示词 + 当前项目上下文；
//  2. notice 非空时插入一条 role=system 的系统通知（前端自动保存表单后的
//     「已自动保存」等提示），位置在系统上下文之后、history 之前；
//  3. history 里的 user / assistant 消息按原序追加（跳过空内容与非法角色）。
//
// 抽成独立函数便于单测消息顺序；错误语义与 AIChat 一致。
func chatMessages(systemContext, notice string, history []AIChatMessage) ([]openai.ChatCompletionMessage, error) {
	if len(history) == 0 || history[len(history)-1].Role != "user" {
		return nil, fmt.Errorf("对话消息不完整：最后一条必须是用户消息")
	}

	messages := make([]openai.ChatCompletionMessage, 0, len(history)+2)
	messages = append(messages, openai.ChatCompletionMessage{
		Role:    openai.ChatMessageRoleSystem,
		Content: systemContext,
	})
	if n := strings.TrimSpace(notice); n != "" {
		messages = append(messages, openai.ChatCompletionMessage{
			Role:    openai.ChatMessageRoleSystem,
			Content: n,
		})
	}

	userCount := 0
	for _, h := range history {
		role := strings.TrimSpace(h.Role)
		if role != openai.ChatMessageRoleUser && role != openai.ChatMessageRoleAssistant {
			continue
		}
		if strings.TrimSpace(h.Content) == "" {
			continue
		}
		if role == openai.ChatMessageRoleUser {
			userCount++
		}
		messages = append(messages, openai.ChatCompletionMessage{Role: role, Content: h.Content})
	}
	if userCount == 0 {
		return nil, fmt.Errorf("没有可发送的对话内容")
	}
	return messages, nil
}

// ListAIModels 请求 {base}/v1/models 获取服务端可用模型列表，供前端模型
// 下拉框使用。baseURL / apiKey 取设置表单的当前值（不依赖已保存的配置，
// 用户在输入框里改完即可拉取），apiKey 可空。
//
// 部分服务（网关、企业端点等）的模型列表接口要求认证：未带 Key 时返回
// 401/403，这里会给出「请先填写 API Key」的明确提示（见 aiErrText）。
func (a *App) ListAIModels(baseURL, apiKey string) ([]string, error) {
	baseURL = strings.TrimSpace(baseURL)
	if baseURL == "" {
		return nil, fmt.Errorf("请先填写 base_url 再获取模型列表")
	}
	apiKey = strings.TrimSpace(apiKey)
	// 前端不持有已保存的 Key（只返回 apiKeySet），所以「刷新模型列表」传空
	// Key 时回退用配置文件里的 Key，避免刚保存就 401。
	if apiKey == "" {
		if saved, err := loadAISettings(); err == nil {
			apiKey = saved.APIKey
		}
	}
	settings := AISettings{BaseURL: baseURL, APIKey: apiKey}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	models, err := a.aiClient(settings).ListModels(ctx)
	if err != nil {
		return nil, fmt.Errorf("获取模型列表失败：%s", aiErrText(err))
	}
	ids := make([]string, 0, len(models.Models))
	for _, m := range models.Models {
		if m.ID != "" {
			ids = append(ids, m.ID)
		}
	}
	return ids, nil
}

// TestAIConnection 用当前配置发一个最小请求，验证 base_url / API Key /
// 模型是否可用。返回 {ok, message}；任何失败都以 ok=false 返回而不是报错，
// 前端据此显示状态提示。
func (a *App) TestAIConnection() (map[string]string, error) {
	s, err := loadAISettings()
	if err != nil {
		return nil, err
	}
	if s.BaseURL == "" || s.Model == "" {
		return map[string]string{
			"ok":      "false",
			"message": "请先填写 base_url 与模型名称并保存",
		}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	resp, err := a.aiClient(s).CreateChatCompletion(ctx, openai.ChatCompletionRequest{
		Model: s.Model,
		Messages: []openai.ChatCompletionMessage{
			{Role: openai.ChatMessageRoleUser, Content: "ping"},
		},
	})
	if err != nil {
		return map[string]string{"ok": "false", "message": aiErrText(err)}, nil
	}
	if len(resp.Choices) == 0 || strings.TrimSpace(resp.Choices[0].Message.Content) == "" {
		return map[string]string{
			"ok":      "false",
			"message": "响应格式不符合 OpenAI 兼容规范（缺少 choices[0].message.content），请检查 base_url 是否指向兼容服务",
		}, nil
	}
	return map[string]string{
		"ok":      "true",
		"message": "连接成功，模型：" + s.Model,
	}, nil
}
