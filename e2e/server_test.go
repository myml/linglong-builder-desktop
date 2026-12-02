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
// it can run in a plain Linux container.
func TestServerSmoke(t *testing.T) {
	if testing.Short() {
		t.Skip("跳过集成测试（-short）")
	}
	app := startServerApp(t)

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
		out = app.callString(t, "Export", dir, content, false)
		if !strings.Contains(out, "fake export ok") {
			t.Fatalf("Export 输出异常：%s", out)
		}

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
