//go:build e2e

package e2e

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestRealLlBuilder is the nightly L4 regression. It uses the real
// ll-builder instead of the fake fixture, so it is opt-in and can take minutes.
func TestRealLlBuilder(t *testing.T) {
	if os.Getenv("E2E_REAL_LL_BUILDER") != "1" {
		t.Skip("设置 E2E_REAL_LL_BUILDER=1 后运行真实 ll-builder 回归")
	}
	if _, err := exec.LookPath("ll-builder"); err != nil {
		t.Skipf("未找到 ll-builder：%v", err)
	}

	app := startDebugApp(t)

	tool := decodeJSON[map[string]any](t, app.call(t, "CheckTool"))
	if tool["available"] != true {
		t.Fatalf("真实 ll-builder 不可用：%v", tool["message"])
	}
	t.Logf("ll-builder 版本：%v", tool["version"])

	root := filepath.Join(app.home, "projects")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("创建项目根目录：%v", err)
	}
	dir := app.callString(t, "CreateProject", root, "real-demo")
	if got := app.callString(t, "ApplyTemplate", "empty", dir); got != dir {
		t.Fatalf("ApplyTemplate = %q", got)
	}
	content := app.callString(t, "ReadProject", dir)

	// Real builds can pull base/runtime layers; allow a generous timeout.
	client := &http.Client{Timeout: 30 * time.Minute}

	raw, err := app.callRaw(client, "Build", dir, content, false)
	if err != nil {
		t.Fatalf("真实 ll-builder build 失败：%v", err)
	}
	t.Logf("build 输出尾部：\n%s", tailString(rawString(raw), 4000))

	raw, err = app.callRaw(client, "Export", dir, content, false)
	if err != nil {
		t.Fatalf("真实 ll-builder export 失败：%v", err)
	}
	t.Logf("export 输出尾部：\n%s", tailString(rawString(raw), 4000))

	uabs, err := filepath.Glob(filepath.Join(dir, "*.uab"))
	if err != nil {
		t.Fatalf("查找 .uab：%v", err)
	}
	if len(uabs) == 0 {
		t.Fatalf("导出成功但项目目录下没有 .uab：%s", dir)
	}
	for _, file := range uabs {
		info, err := os.Stat(file)
		if err != nil {
			t.Fatalf("检查 %s：%v", file, err)
		}
		if info.Size() == 0 {
			t.Fatalf("导出产物为空：%s", file)
		}
		t.Logf("导出产物：%s (%d bytes)", file, info.Size())
	}
}

func rawString(raw json.RawMessage) string {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return string(raw)
}

func tailString(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return "...(截断)...\n" + s[len(s)-max:]
}
