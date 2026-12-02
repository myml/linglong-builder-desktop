package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestListTemplates(t *testing.T) {
	app := &App{}
	list, err := app.ListTemplates()
	if err != nil {
		t.Fatalf("ListTemplates: %v", err)
	}
	if len(list) == 0 {
		t.Fatal("no templates embedded")
	}
	var found bool
	for _, tmpl := range list {
		if tmpl.ID == "empty" && strings.Contains(tmpl.YAML, "builder_ui") {
			found = true
		}
	}
	if !found {
		t.Fatal("empty template (with builder_ui) not found in embedded list")
	}
}

func TestApplyTemplateCopiesIntoProjectDir(t *testing.T) {
	app := &App{}
	dir := t.TempDir()
	project := filepath.Join(dir, "my-project")
	target, err := app.ApplyTemplate("empty", project)
	if err != nil {
		t.Fatalf("ApplyTemplate: %v", err)
	}
	if target != project {
		t.Fatalf("target = %q, want %q (copied into project dir)", target, project)
	}
	if _, err := os.Stat(filepath.Join(project, "linglong.yaml")); err != nil {
		t.Fatalf("linglong.yaml not copied: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(project, "linglong.yaml"))
	if err != nil || !strings.Contains(string(data), "org.example.demo") {
		t.Fatalf("copied linglong.yaml content mismatch: %v", err)
	}

	if _, err := app.ApplyTemplate("no-such-template", project); err == nil {
		t.Fatal("expected error for unknown template id")
	}
}

func TestCreateProjectValidationAndDuplicate(t *testing.T) {
	app := &App{}
	root := t.TempDir()

	if _, err := app.CreateProject(root, ""); err == nil {
		t.Fatal("expected error for empty name")
	}
	if _, err := app.CreateProject(root, "a/b"); err == nil {
		t.Fatal("expected error for name containing slash")
	}
	if _, err := app.CreateProject(root, ".."); err == nil {
		t.Fatal("expected error for ..")
	}

	dir, err := app.CreateProject(root, "demo-app")
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if filepath.Base(dir) != "demo-app" {
		t.Fatalf("base = %q, want demo-app", filepath.Base(dir))
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("project dir not created: %v", err)
	}
	if _, err := app.CreateProject(root, "demo-app"); err == nil {
		t.Fatal("expected duplicate-name error")
	}
}

func TestRecentAndOpenProject(t *testing.T) {
	app := &App{}
	root := t.TempDir()
	recentFilePathOverride = filepath.Join(t.TempDir(), "recent.json")
	t.Cleanup(func() { recentFilePathOverride = "" })

	// 没有最近项目时返回空列表
	if list, err := app.ListRecentProjects(); err != nil || len(list) != 0 {
		t.Fatalf("expected empty recent list, got %v, err=%v", list, err)
	}

	dir, err := app.CreateProject(root, "demo-app")
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	// 新建后应出现在最近列表
	if list, err := app.ListRecentProjects(); err != nil || len(list) != 1 || list[0].Dir != dir {
		t.Fatalf("recent list mismatch: %+v, err=%v", list, err)
	}

	// 无 linglong.yaml 时 OpenProject 应报错
	if _, err := app.OpenProject(dir); err == nil {
		t.Fatal("expected error opening project without linglong.yaml")
	}

	// 写入 linglong.yaml 后可打开
	if err := os.WriteFile(filepath.Join(dir, "linglong.yaml"), []byte("version: '1'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if opened, err := app.OpenProject(dir); err != nil || opened != dir {
		t.Fatalf("OpenProject = %q, err=%v", opened, err)
	}
	if content, err := app.ReadProject(dir); err != nil || !strings.Contains(content, "version: '1'") {
		t.Fatalf("ReadProject = %q, err=%v", content, err)
	}
}

// TestRunCommandStreamCollectsAndStripsANSI 验证流式命令执行能收集完整输出、
// 剥离 ANSI 转义，并把 \r 进度行拆成独立行（前端实时日志依赖该行为）。
func TestRunCommandStreamCollectsAndStripsANSI(t *testing.T) {
	app := &App{}
	out, err := app.runCommandStream("build", "", nil,
		"/bin/sh", "-c", "printf '\\033[31mred line\\033[0m\\nnext\\rprogress\\n'")
	if err != nil {
		t.Fatalf("runCommandStream: %v", err)
	}
	if strings.Contains(out, "\x1b[") {
		t.Fatalf("ANSI escapes not stripped: %q", out)
	}
	for _, want := range []string{"red line", "next", "progress"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output missing %q: %q", want, out)
		}
	}
}

func TestSaveProfileWritesAndRemoves(t *testing.T) {
	app := &App{}
	dir := t.TempDir()

	// 写入：环境变量在前、前置命令在后
	content := "export A=1\nKEY=VALUE\n\nmkdir -p $HOME/.config/foo\n"
	got, err := app.SaveProfile(dir, content)
	if err != nil {
		t.Fatalf("SaveProfile: %v", err)
	}
	if got != filepath.Join(dir, "profile") {
		t.Fatalf("SaveProfile path = %q, want profile in project dir", got)
	}
	data, err := os.ReadFile(filepath.Join(dir, "profile"))
	if err != nil {
		t.Fatalf("read profile: %v", err)
	}
	if string(data) != content {
		t.Fatalf("profile content = %q, want %q", data, content)
	}

	// 空内容：删除已有 profile 文件
	if _, err := app.SaveProfile(dir, "   \n"); err != nil {
		t.Fatalf("SaveProfile(empty): %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "profile")); !os.IsNotExist(err) {
		t.Fatal("expected profile file removed after empty save")
	}
}

func TestFileURIEscapesPath(t *testing.T) {
	got := fileURI("/home/u/my project/linglong.yaml")
	const want = "file:///home/u/my%20project/linglong.yaml"
	if got != want {
		t.Fatalf("fileURI = %q, want %q", got, want)
	}
}

func TestRevealProjectFileValidation(t *testing.T) {
	app := &App{}
	if _, err := app.RevealProjectFile(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("RevealProjectFile on missing dir: want error")
	}
	if _, err := app.RevealProjectFile(t.TempDir()); err == nil {
		t.Fatal("RevealProjectFile without linglong.yaml: want error")
	}
}
