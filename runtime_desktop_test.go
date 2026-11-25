//go:build !server

package main

// 桌面构建（默认构建）专属单测：与服务端模式（-tags server）的
// runtime_server_test.go 互补，验证窗口/对话框相关的模式判断。

import "testing"

// TestRuntimeInfoDesktop 验证桌面构建下 RuntimeInfo 返回 mode=desktop。
func TestRuntimeInfoDesktop(t *testing.T) {
	app := &App{}
	info, err := app.RuntimeInfo()
	if err != nil {
		t.Fatalf("RuntimeInfo: %v", err)
	}
	if info["mode"] != "desktop" {
		t.Fatalf("RuntimeInfo mode = %q, want desktop", info["mode"])
	}
}

// TestRequireDesktopDesktopBuild 验证桌面构建下 requireDesktop 返回 nil（允许使用系统对话框）。
func TestRequireDesktopDesktopBuild(t *testing.T) {
	if err := requireDesktop(); err != nil {
		t.Fatalf("requireDesktop in desktop build should pass, got: %v", err)
	}
}
