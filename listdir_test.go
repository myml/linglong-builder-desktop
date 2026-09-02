package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestListDirectoryFiltersHiddenAndSorts 验证目录浏览接口：过滤 "." 开头的隐藏项、
// 目录排在文件之前、各自按名称（不区分大小写）排序。
func TestListDirectoryFiltersHiddenAndSorts(t *testing.T) {
	root := t.TempDir()
	// 目录：普通 + 隐藏
	for _, d := range []string{"zeta-dir", "Alpha-dir", ".hidden-dir", "mid-dir"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// 文件：普通 + 隐藏
	for _, f := range []string{"beta-file.txt", "aaa-file", ".hidden-file"} {
		if err := os.WriteFile(filepath.Join(root, f), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	app := &App{}
	entries, err := app.ListDirectory(root)
	if err != nil {
		t.Fatalf("ListDirectory: %v", err)
	}

	// 隐藏项必须被过滤
	for _, e := range entries {
		if strings.HasPrefix(e.Name, ".") {
			t.Fatalf("hidden entry leaked: %q", e.Name)
		}
	}

	// 目录在前、文件在后
	wantOrder := []string{"Alpha-dir", "mid-dir", "zeta-dir", "aaa-file", "beta-file.txt"}
	if len(entries) != len(wantOrder) {
		t.Fatalf("entries = %d, want %d (%v)", len(entries), len(wantOrder), names(entries))
	}
	for i, want := range wantOrder {
		if entries[i].Name != want {
			t.Fatalf("entry[%d] = %q, want %q (order: %v)", i, entries[i].Name, want, names(entries))
		}
	}
	// 路径必须是绝对路径且指向正确位置
	for _, e := range entries {
		if !filepath.IsAbs(e.Path) || e.Path != filepath.Join(root, e.Name) {
			t.Fatalf("entry path = %q, want %q", e.Path, filepath.Join(root, e.Name))
		}
	}
	// 目录项的 IsDir 标记正确
	if !entries[0].IsDir || entries[3].IsDir {
		t.Fatalf("IsDir flags wrong: %+v", entries)
	}
}

func names(entries []DirEntry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Name
	}
	return out
}

// TestListDirectoryEmpty 验证空目录返回空列表而不是报错。
func TestListDirectoryEmpty(t *testing.T) {
	root := t.TempDir()
	app := &App{}
	entries, err := app.ListDirectory(root)
	if err != nil {
		t.Fatalf("ListDirectory(empty): %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected 0 entries, got %v", names(entries))
	}
}

// TestListDirectoryErrors 验证错误路径：目标不存在 / 目标是文件而非目录。
func TestListDirectoryErrors(t *testing.T) {
	app := &App{}
	root := t.TempDir()

	if _, err := app.ListDirectory(filepath.Join(root, "no-such-dir")); err == nil {
		t.Fatal("expected error for non-existent directory")
	}
	f := filepath.Join(root, "some-file.txt")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := app.ListDirectory(f); err == nil {
		t.Fatal("expected error for file path (not a directory)")
	}
}

// TestListDirectoryTildeExpansion 验证 "~/" 前缀会展开为真实家目录。
func TestListDirectoryTildeExpansion(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	app := &App{}
	entries, err := app.ListDirectory("~")
	if err != nil {
		t.Fatalf("ListDirectory(~): %v", err)
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Path, home) {
			t.Fatalf("entry path %q not under home %q", e.Path, home)
		}
	}
}

// TestExpandHome 验证 expandHome 的展开与清理逻辑。
func TestExpandHome(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	if p, err := expandHome("~"); err != nil || p != home {
		t.Fatalf("expandHome(~) = %q, err=%v, want %q", p, err, home)
	}
	if p, err := expandHome("~/x/y"); err != nil || p != filepath.Join(home, "x/y") {
		t.Fatalf("expandHome(~/) = %q, err=%v, want %q", p, err, filepath.Join(home, "x/y"))
	}
	if p, err := expandHome("/abs/path"); err != nil || p != "/abs/path" {
		t.Fatalf("expandHome(abs) = %q, err=%v", p, err)
	}
	if p, err := expandHome(""); err != nil || p != "." {
		t.Fatalf("expandHome('') = %q, err=%v", p, err)
	}
}

// TestRuntimeInfoDesktop 验证桌面构建（单测默认构建）下 RuntimeInfo 返回 mode=desktop。
// server 模式（-tags server）下 application.System.IsServer() 会编译期为 true，
// 该分支由构建标签决定，需用 go build -tags server 单独验证。
func TestRuntimeInfoDesktop(t *testing.T) {
	app := &App{}
	info, err := app.RuntimeInfo()
	if err != nil {
		t.Fatalf("RuntimeInfo: %v", err)
	}
	if info["mode"] != "desktop" {
		t.Fatalf("RuntimeInfo mode = %q, want desktop (unit tests run as desktop build)", info["mode"])
	}
}

// TestRequireDesktopDesktopBuild 验证桌面构建下 requireDesktop 返回 nil（允许使用系统对话框）。
func TestRequireDesktopDesktopBuild(t *testing.T) {
	if err := requireDesktop(); err != nil {
		t.Fatalf("requireDesktop in desktop build should pass, got: %v", err)
	}
}

// TestHasLinglongYaml 验证确认打开目录前的项目校验：含 linglong.yaml 返回 true，
// 不含返回 false，且对 "~" 前缀正常展开。
func TestHasLinglongYaml(t *testing.T) {
	app := &App{}
	with := t.TempDir()
	if err := os.WriteFile(filepath.Join(with, "linglong.yaml"), []byte("app: test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	without := t.TempDir()
	if err := os.MkdirAll(filepath.Join(without, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}

	if ok, err := app.HasLinglongYaml(with); err != nil || !ok {
		t.Fatalf("HasLinglongYaml(with yaml) = %v, err=%v, want true", ok, err)
	}
	if ok, err := app.HasLinglongYaml(without); err != nil || ok {
		t.Fatalf("HasLinglongYaml(without yaml) = %v, err=%v, want false", ok, err)
	}
	// 空目录也应返回 false 而不是报错（目录不存在会返回 false,nil）。
	if ok, err := app.HasLinglongYaml(filepath.Join(without, "sub")); err != nil || ok {
		t.Fatalf("HasLinglongYaml(empty subdir) = %v, err=%v, want false", ok, err)
	}
	// 不存在路径：返回 false（不报错）。
	if ok, err := app.HasLinglongYaml(filepath.Join(with, "no-such-dir")); err != nil || ok {
		t.Fatalf("HasLinglongYaml(missing) = %v, err=%v, want false", ok, err)
	}
}
