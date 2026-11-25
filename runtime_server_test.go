//go:build server

package main

// 服务端模式（-tags server）专属单测：验证 RuntimeInfo / requireDesktop 的
// 无头行为与桌面版不同，确保前端能正确切到「目录浏览」而不是调用系统对话框。

import (
	"strings"
	"testing"
)

// TestRuntimeInfoServerMode 验证服务端构建下 RuntimeInfo 返回 mode=server。
func TestRuntimeInfoServerMode(t *testing.T) {
	app := &App{}
	info, err := app.RuntimeInfo()
	if err != nil {
		t.Fatalf("RuntimeInfo: %v", err)
	}
	if info["mode"] != "server" {
		t.Fatalf("RuntimeInfo mode = %q, want server", info["mode"])
	}
}

// TestRequireDesktopInServerMode 验证需要原生对话框的接口在服务端模式下明确报错，
// 而不是调用不存在的窗口/对话框导致崩溃。
func TestRequireDesktopInServerMode(t *testing.T) {
	err := requireDesktop()
	if err == nil {
		t.Fatal("requireDesktop() = nil in server mode, want error")
	}
	if !strings.Contains(err.Error(), "服务端模式") {
		t.Fatalf("requireDesktop() error = %q, want 包含「服务端模式」", err)
	}
}
