//go:build e2e

package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestDebugBridge exercises the real desktop binary through its debug bridge
// in both packaging modes:
//
//   - host: a normal desktop binary calls ll-builder directly;
//   - linglong: LINGLONG_APPID is set, so every builder call must go through
//     systemd-run -> host-run.sh, as it does inside a Linglong package.
func TestDebugBridge(t *testing.T) {
	if testing.Short() {
		t.Skip("跳过集成测试（-short）")
	}

	modes := []struct {
		name  string
		start func(*testing.T) *testApp
	}{
		{name: "host", start: startDebugApp},
		{name: "linglong", start: startDebugAppLinglong},
	}
	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			testDebugBridgeContract(t, mode.start(t), mode.name)
		})
	}
}

func testDebugBridgeContract(t *testing.T, app *testApp, mode string) {
	t.Helper()

	t.Run("runtime info", func(t *testing.T) {
		info := decodeJSON[map[string]string](t, app.call(t, "RuntimeInfo"))
		if info["mode"] != "desktop" {
			t.Fatalf("RuntimeInfo.mode = %q，期望 desktop", info["mode"])
		}
		if info["version"] == "" {
			t.Fatal("RuntimeInfo.version 为空")
		}
	})

	t.Run("check tool", func(t *testing.T) {
		tool := decodeJSON[map[string]any](t, app.call(t, "CheckTool"))
		if tool["available"] != true {
			t.Fatalf("CheckTool.available = %v，期望 true；message=%v", tool["available"], tool["message"])
		}
		version, _ := tool["version"].(string)
		if !strings.Contains(version, "9.9.9") {
			t.Fatalf("CheckTool.version = %q，期望 fake 版本 9.9.9", version)
		}
		app.assertBridgeMode(t, mode, "check", "")
		if !strings.Contains(app.readFakeLog(t), "args=--version") {
			t.Fatalf("fake ll-builder 未收到 --version：\n%s", app.readFakeLog(t))
		}
	})

	t.Run("templates", func(t *testing.T) {
		type templateInfo struct {
			ID   string `json:"id"`
			YAML string `json:"yaml"`
		}
		list := decodeJSON[[]templateInfo](t, app.call(t, "ListTemplates"))
		found := false
		for _, item := range list {
			if item.ID == "empty" {
				found = true
				if !strings.Contains(item.YAML, "package:") {
					t.Fatalf("empty 模板内容异常：%s", item.YAML)
				}
			}
		}
		if !found {
			t.Fatalf("ListTemplates 未返回 empty 模板：%+v", list)
		}
	})

	root := filepath.Join(app.home, "projects")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("创建项目根目录：%v", err)
	}

	var projectDir, content string

	t.Run("create project", func(t *testing.T) {
		projectDir = app.callString(t, "CreateProject", root, "demo-e2e")
		if projectDir != filepath.Join(root, "demo-e2e") {
			t.Fatalf("CreateProject = %q", projectDir)
		}
		if _, err := os.Stat(projectDir); err != nil {
			t.Fatalf("项目目录未创建：%v", err)
		}
	})

	t.Run("apply template", func(t *testing.T) {
		got := app.callString(t, "ApplyTemplate", "empty", projectDir)
		if got != projectDir {
			t.Fatalf("ApplyTemplate = %q", got)
		}
		data, err := os.ReadFile(filepath.Join(projectDir, "linglong.yaml"))
		if err != nil {
			t.Fatalf("读取模板文件：%v", err)
		}
		if !strings.Contains(string(data), "org.example.demo") {
			t.Fatalf("模板内容异常：%s", data)
		}
	})

	t.Run("read project", func(t *testing.T) {
		content = app.callString(t, "ReadProject", projectDir)
		if !strings.Contains(content, "package:") {
			t.Fatalf("ReadProject 内容异常：%s", content)
		}
	})

	t.Run("open project and recent list", func(t *testing.T) {
		opened := app.callString(t, "OpenProject", projectDir)
		if opened != projectDir {
			t.Fatalf("OpenProject = %q", opened)
		}
		type recentProject struct {
			Dir         string `json:"dir"`
			Name        string `json:"name"`
			ID          string `json:"id"`
			Description string `json:"description"`
		}
		list := decodeJSON[[]recentProject](t, app.call(t, "ListRecentProjects"))
		if len(list) == 0 {
			t.Fatal("ListRecentProjects 为空")
		}
		if list[0].Dir != projectDir {
			t.Fatalf("最近项目第一项 = %q，期望 %q", list[0].Dir, projectDir)
		}
		if list[0].ID != "org.example.demo" {
			t.Fatalf("最近项目 ID = %q，期望 org.example.demo", list[0].ID)
		}
	})

	t.Run("build streams cmd:log", func(t *testing.T) {
		stream := app.events(t)
		defer stream.close()

		out := app.callString(t, "Build", projectDir, content, true)
		if !strings.Contains(out, "fake build ok") {
			t.Fatalf("Build 输出异常：%s", out)
		}

		ev := stream.wait(t, "cmd:log", 10*time.Second)
		var parts []string
		if err := json.Unmarshal(ev.Data, &parts); err != nil {
			t.Fatalf("cmd:log data = %s：%v", ev.Data, err)
		}
		if len(parts) < 2 || parts[0] != "build" || !strings.Contains(parts[1], "fake build ok") {
			t.Fatalf("cmd:log = %#v", parts)
		}

		log := app.readFakeLog(t)
		for _, want := range []string{
			"cwd=" + projectDir,
			"args=build -f linglong.yaml",
			"LINYAPS_BACKTRACE=true",
			"LINYAPS_LOG_LEVEL=DEBUG",
		} {
			if !strings.Contains(log, want) {
				t.Fatalf("fake ll-builder 日志缺少 %q：\n%s", want, log)
			}
		}
		app.assertBridgeMode(t, mode, "build", projectDir)
	})

	t.Run("run emits run:exit", func(t *testing.T) {
		stream := app.events(t)
		defer stream.close()

		out := app.callString(t, "Run", projectDir, content, false)
		if !strings.Contains(out, "fake run ok") {
			t.Fatalf("Run 输出异常：%s", out)
		}

		ev := stream.wait(t, "run:exit", 10*time.Second)
		var payload []any
		if err := json.Unmarshal(ev.Data, &payload); err != nil {
			t.Fatalf("run:exit data = %s：%v", ev.Data, err)
		}
		if len(payload) < 1 || payload[0] != float64(0) {
			t.Fatalf("run:exit = %#v，期望退出码 0", payload)
		}
		app.assertBridgeMode(t, mode, "run", projectDir)
	})

	t.Run("export", func(t *testing.T) {
		out := app.callString(t, "Export", projectDir, content, false)
		if !strings.Contains(out, "fake export ok") {
			t.Fatalf("Export 输出异常：%s", out)
		}
		log := app.readFakeLog(t)
		if !strings.Contains(log, "args=export -f linglong.yaml") {
			t.Fatalf("fake ll-builder 未收到 export：\n%s", log)
		}
		app.assertBridgeMode(t, mode, "export", projectDir)
	})

	t.Run("save profile", func(t *testing.T) {
		path := app.callString(t, "SaveProfile", projectDir, "export E2E=1\n")
		if path != filepath.Join(projectDir, "profile") {
			t.Fatalf("SaveProfile = %q", path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("读取 profile：%v", err)
		}
		if string(data) != "export E2E=1\n" {
			t.Fatalf("profile 内容 = %q", data)
		}
	})
}
