//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestServerSmoke checks that the headless `-tags server` build still exposes
// the same Wails service surface. It deliberately avoids GTK and a browser so
// it can run in a plain Linux container. Both packaging modes are covered:
// direct ll-builder on the host, and systemd-run -> host-run.sh when
// LINGLONG_APPID marks the process as running inside a Linglong package.
func TestServerSmoke(t *testing.T) {
	if testing.Short() {
		t.Skip("跳过集成测试（-short）")
	}
	modes := []struct {
		name  string
		start func(*testing.T) *testApp
	}{
		{name: "host", start: startServerApp},
		{name: "linglong", start: startServerAppLinglong},
	}
	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			testServerSmokeContract(t, mode.start(t), mode.name)
		})
	}
}

func testServerSmokeContract(t *testing.T, app *testApp, mode string) {
	t.Helper()

	t.Run("runtime info", func(t *testing.T) {
		info := decodeJSON[map[string]string](t, app.call(t, "RuntimeInfo"))
		if info["mode"] != "server" {
			t.Fatalf("RuntimeInfo.mode = %q，期望 server", info["mode"])
		}
	})

	t.Run("check tool", func(t *testing.T) {
		tool := decodeJSON[map[string]any](t, app.call(t, "CheckTool"))
		if tool["available"] != true {
			t.Fatalf("CheckTool.available = %v，期望 true", tool["available"])
		}
		version, _ := tool["version"].(string)
		if !strings.Contains(version, "9.9.9") {
			t.Fatalf("CheckTool.version = %q，期望 fake 版本 9.9.9", version)
		}
		app.assertBridgeMode(t, mode, "check", "")
	})

	t.Run("project lifecycle", func(t *testing.T) {
		root := filepath.Join(app.home, "projects")
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatalf("创建项目根目录：%v", err)
		}

		entries := decodeJSON[[]struct {
			Name  string `json:"name"`
			Path  string `json:"path"`
			IsDir bool   `json:"isDir"`
		}](t, app.call(t, "ListDirectory", root))
		if len(entries) != 0 {
			t.Fatalf("空目录的 ListDirectory 应为空，实际 %+v", entries)
		}

		dir := app.callString(t, "CreateProject", root, "server-demo")
		if dir != filepath.Join(root, "server-demo") {
			t.Fatalf("CreateProject = %q", dir)
		}
		if got := app.callString(t, "ApplyTemplate", "empty", dir); got != dir {
			t.Fatalf("ApplyTemplate = %q", got)
		}
		content := app.callString(t, "ReadProject", dir)
		if !strings.Contains(content, "org.example.demo") {
			t.Fatalf("ReadProject 内容异常：%s", content)
		}

		out := app.callString(t, "Build", dir, content, false)
		if !strings.Contains(out, "fake build ok") {
			t.Fatalf("Build 输出异常：%s", out)
		}
		app.assertBridgeMode(t, mode, "build", dir)

		out = app.callString(t, "Export", dir, content, false)
		if !strings.Contains(out, "fake export ok") {
			t.Fatalf("Export 输出异常：%s", out)
		}
		app.assertBridgeMode(t, mode, "export", dir)

		log := app.readFakeLog(t)
		for _, want := range []string{
			"cwd=" + dir,
			"args=build -f linglong.yaml",
			"args=export -f linglong.yaml",
		} {
			if !strings.Contains(log, want) {
				t.Fatalf("fake ll-builder 日志缺少 %q：\n%s", want, log)
			}
		}
	})
}
