//go:build e2e

package e2e

import (
	"net/http"
	"os"
	"testing"
	"time"
)

// TestChooseDirectoryDialog is the L5 regression for the GTK4 GSettings schema
// packaging bug: opening a native file chooser used to abort the process when
// the schema was missing. A bare Xvfb may only show a 1x1 hidden window, so the
// assertion is "the process survives while the dialog request is pending",
// not a screenshot.
func TestChooseDirectoryDialog(t *testing.T) {
	if os.Getenv("E2E_DIALOG") != "1" {
		t.Skip("设置 E2E_DIALOG=1 后运行 GTK 对话框回归")
	}
	app := startDebugApp(t)

	done := make(chan error, 1)
	go func() {
		// The dialog blocks until a user selects/cancels; the short timeout is
		// only here to unblock the goroutine when the test process tears down.
		_, err := app.callRaw(&http.Client{Timeout: 5 * time.Second}, "ChooseDirectory")
		done <- err
	}()

	select {
	case err := <-done:
		if healthErr := app.health(); healthErr != nil {
			t.Fatalf("打开目录对话框后应用不可用（疑似 GSettings schema 崩溃）：%v\n%s", healthErr, app.tailLog(100))
		}
		t.Skipf("对话框在当前 Xvfb/DBus 环境下立即返回，无法观察挂起状态：%v", err)
	case <-time.After(2 * time.Second):
	}

	if err := app.health(); err != nil {
		t.Fatalf("目录对话框打开 2 秒后应用不可用（疑似 GSettings schema 崩溃）：%v\n%s", err, app.tailLog(100))
	}
	select {
	case <-app.done:
		t.Fatalf("目录对话框打开后应用提前退出：%v\n%s", app.waitErr, app.tailLog(100))
	default:
	}
}
