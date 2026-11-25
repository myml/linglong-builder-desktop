package main

// 可选的真实端点集成测试：用环境变量 AI_LIVE_BASE_URL / AI_LIVE_API_KEY /
// AI_LIVE_MODEL 指向任意 OpenAI 兼容服务，跑「保存配置 → 测试连接 →
// 完整工具循环对话」全链路。未设置环境变量时自动跳过，
// 不影响日常 `go test ./...`。凭据只来自环境变量，不写入任何文件。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLiveAI(t *testing.T) {
	baseURL := os.Getenv("AI_LIVE_BASE_URL")
	apiKey := os.Getenv("AI_LIVE_API_KEY")
	model := os.Getenv("AI_LIVE_MODEL")
	if baseURL == "" || apiKey == "" || model == "" {
		t.Skip("AI_LIVE_* env vars not set")
	}

	old := aiFilePathOverride
	aiFilePathOverride = filepath.Join(t.TempDir(), "ai.json")
	defer func() { aiFilePathOverride = old }()

	app := &App{}

	// 1) 保存配置
	view, err := app.SaveAISettings(baseURL, apiKey, model)
	if err != nil {
		t.Fatalf("SaveAISettings: %v", err)
	}
	t.Logf("saved: baseURL=%s model=%s apiKeySet=%s", view["baseURL"], view["model"], view["apiKeySet"])

	// 2) 测试连接
	r, err := app.TestAIConnection()
	if err != nil {
		t.Fatalf("TestAIConnection err: %v", err)
	}
	t.Logf("TestAIConnection: ok=%s message=%s", r["ok"], r["message"])
	if r["ok"] != "true" {
		t.Fatalf("TestAIConnection failed")
	}

	// 3) 模型列表（带 Key）：应包含要用的模型。
	models, err := app.ListAIModels(baseURL, apiKey)
	if err != nil {
		t.Fatalf("ListAIModels err: %v", err)
	}
	t.Logf("models: %v", models)
	found := false
	for _, m := range models {
		if m == model {
			found = true
		}
	}
	if !found {
		t.Fatalf("model %q not in list %v", model, models)
	}

	// 4) 列表接口要求认证：无 Key 时应给出「请先填写 API Key」类提示。
	if _, err := app.ListAIModels(baseURL, ""); err == nil || !strings.Contains(err.Error(), "API Key") {
		t.Logf("注意：无 Key 时模型列表未要求认证（err=%v）", err)
	} else {
		t.Logf("无 Key 获取列表被拒，提示：%s", err)
	}

	// 3) 完整工具循环：项目目录放一个明显配置不全的 linglong.yaml，
	//    让模型读文件并给出结论（真实调用大模型）。
	proj := t.TempDir()
	yaml := `version: "1"
package:
  id: org.example.demo
  name: demo
  version: 1.0.0
  kind: app
base: org.deepin.base/23.0.0
runtime: org.deepin.Runtime/23.0.0
command:
  - /opt/apps/org.example.demo/files/bin/demo
build:
  kind: manual
  manual:
    build: |
      echo "building demo"
`
	if err := os.WriteFile(filepath.Join(proj, "linglong.yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}

	log := `[ll-builder] 正在构建 org.example.demo…
==> 解析 linglong.yaml
error: 缺少 build 阶段必须的构建命令：没有找到 sources 或 build 配置
ll-builder build 失败：exit status 1
`
	prompt := "这个项目的配置有什么问题？可以读文件确认。\n\n最近一次构建日志：\n" + log
	start := time.Now()
	out, err := app.AIChat("live-test", proj, yaml, "", "build", log, "",
		[]AIChatMessage{{Role: "user", Content: prompt}})
	t.Logf("AIChat took %s", time.Since(start))
	if err != nil {
		t.Fatalf("AIChat err: %v", err)
	}
	t.Logf("=== AI 回复（%d 字符）===", len(out))
	t.Logf("%s", out)
	if strings.TrimSpace(out) == "" {
		t.Fatal("AI returned empty result")
	}
}
