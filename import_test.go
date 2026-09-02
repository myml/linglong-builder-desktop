package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// setupGitRepo 在临时目录初始化一个本地 git 仓库（可选是否自带 linglong.yaml），
// 返回仓库绝对路径，供 ImportProject 用 file:// URL 克隆。
func setupGitRepo(t *testing.T, withYaml bool) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repo-src")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	if withYaml {
		if err := os.WriteFile(filepath.Join(repo, "linglong.yaml"),
			[]byte("version: '1'\nid: com.example.imported\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	} else {
		if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hello\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("add", ".")
	run("commit", "-q", "-m", "init")
	return repo
}

// useTempRecent 把最近项目记录指到临时文件，避免污染真实用户配置。
func useTempRecent(t *testing.T) {
	t.Helper()
	recentFilePathOverride = filepath.Join(t.TempDir(), "recent.json")
	t.Cleanup(func() { recentFilePathOverride = "" })
}

// TestImportProjectClonesAndKeepsYaml 仓库自带 linglong.yaml 时应原样保留。
func TestImportProjectClonesAndKeepsYaml(t *testing.T) {
	useTempRecent(t)
	app := &App{}
	repo := setupGitRepo(t, true)
	root := t.TempDir()

	dir, err := app.ImportProject("file://"+repo, root, "")
	if err != nil {
		t.Fatalf("ImportProject: %v", err)
	}
	if want := filepath.Join(root, "repo-src"); dir != want {
		t.Fatalf("dir = %q, want %q", dir, want)
	}
	data, err := os.ReadFile(filepath.Join(dir, "linglong.yaml"))
	if err != nil {
		t.Fatalf("cloned linglong.yaml missing: %v", err)
	}
	if !strings.Contains(string(data), "com.example.imported") {
		t.Fatalf("cloned linglong.yaml content mismatch: %q", data)
	}
	// 导入后应出现在最近项目列表
	if list, _ := app.ListRecentProjects(); len(list) == 0 || list[0].Dir != dir {
		t.Fatalf("recent list missing imported dir: %+v", list)
	}
}

// TestImportProjectAddsEmptyTemplate 仓库没有 linglong.yaml 时应自动补空模板。
func TestImportProjectAddsEmptyTemplate(t *testing.T) {
	useTempRecent(t)
	app := &App{}
	repo := setupGitRepo(t, false)
	root := t.TempDir()

	dir, err := app.ImportProject("file://"+repo, root, "")
	if err != nil {
		t.Fatalf("ImportProject: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "linglong.yaml"))
	if err != nil {
		t.Fatalf("linglong.yaml not auto-added: %v", err)
	}
	if !strings.Contains(string(data), "builder_ui") {
		t.Fatalf("empty template content mismatch: %q", data)
	}
}

// TestImportProjectCustomName 自定义项目名应克隆到指定子目录，且空模板兜底仍生效。
func TestImportProjectCustomName(t *testing.T) {
	useTempRecent(t)
	app := &App{}
	repo := setupGitRepo(t, false)
	root := t.TempDir()

	dir, err := app.ImportProject("file://"+repo, root, "my-custom-dir")
	if err != nil {
		t.Fatalf("ImportProject: %v", err)
	}
	if want := filepath.Join(root, "my-custom-dir"); dir != want {
		t.Fatalf("dir = %q, want %q", dir, want)
	}
	if _, err := os.Stat(filepath.Join(dir, "linglong.yaml")); err != nil {
		t.Fatalf("linglong.yaml not auto-added for custom name: %v", err)
	}
}

// TestImportProjectValidation 校验空地址、非法地址、非法/重复项目名与目标目录已存在等错误分支。
func TestImportProjectValidation(t *testing.T) {
	useTempRecent(t)
	app := &App{}
	root := t.TempDir()

	if _, err := app.ImportProject("", root, ""); err == nil {
		t.Fatal("expected error for empty git url")
	}
	if _, err := app.ImportProject("   ", root, ""); err == nil {
		t.Fatal("expected error for blank git url")
	}
	if _, err := app.ImportProject("-x https://example.com/a", root, ""); err == nil {
		t.Fatal("expected error for url starting with dash")
	}
	// 项目名含路径分隔符 / 或 \ 时报错
	if _, err := app.ImportProject("file:///x/repo", root, "a/b"); err == nil {
		t.Fatal("expected error for name containing slash")
	}
	if _, err := app.ImportProject("file:///x/repo", root, "a\\b"); err == nil {
		t.Fatal("expected error for name containing backslash")
	}
	// 项目名为 "." / ".." 时报错
	if _, err := app.ImportProject("file:///x/repo", root, "."); err == nil {
		t.Fatal("expected error for name .")
	}
	if _, err := app.ImportProject("file:///x/repo", root, ".."); err == nil {
		t.Fatal("expected error for name ..")
	}
	// 目标目录已存在时报错（自定义名与已存在目录重名）
	if err := os.MkdirAll(filepath.Join(root, "demo-app"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := app.ImportProject("file:///nonexistent/repo-src", root, "demo-app"); err == nil {
		t.Fatal("expected error for existing target dir")
	}
	// 无法从地址推断项目名且未填写时报错
	if _, err := app.ImportProject("https://example.com/..", root, ""); err == nil {
		t.Fatal("expected error for undeducible repo name")
	}
}

// TestRepoNameFromURL 覆盖 https / scp 风格 / 带参数 / 末尾斜杠等地址的仓库名推断。
func TestRepoNameFromURL(t *testing.T) {
	cases := map[string]string{
		"https://github.com/org/my-app.git": "my-app",
		"git@github.com:org/my-app.git":     "my-app",
		"git@github.com:my-app.git":         "my-app",
		"https://example.com/a/b/":          "b",
		"https://example.com/a/b?x=1#frag":  "b",
		"file:///tmp/x/repo-src":            "repo-src",
		"https://example.com/..":            "",
		"https://example.com/":              "",
	}
	for in, want := range cases {
		if got := repoNameFromURL(in); got != want {
			t.Errorf("repoNameFromURL(%q) = %q, want %q", in, got, want)
		}
	}
}
