package main

import (
	"bufio"
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// cmdLogEvent 是构建/运行/导出命令的实时日志推送事件。
// 每推出一行输出触发一次，payload 为 (logType, line)：
// logType 取值 build / run / export，前端据此路由到对应日志区。
const cmdLogEvent = "cmd:log"

// runExitEvent 是「测试运行」进程退出事件：payload 为 (code int, errMsg string)，
// 前端据此把「运行中」状态复位（AI 触发的试运行可能在工具返回后才退出）。
const runExitEvent = "run:exit"

// templatesFS 嵌入项目根目录 templates/ 下的所有模板（每个模板一个子目录）。
// 桌面版离线可用；新增模板目录后需重新 wails build 才会被收录。
//
//go:embed templates
var templatesFS embed.FS

// TemplateInfo 描述一个模板：ID 为模板目录名，YAML 为目录内 linglong.yaml 的内容，
// 前端解析该 YAML 得到 UI 元信息（builder_ui）与表单初始值。
type TemplateInfo struct {
	ID   string `json:"id"`
	YAML string `json:"yaml"`
}

// ListTemplates 扫描 templates/ 下所有模板目录，返回每个模板的 linglong.yaml 内容。
func (a *App) ListTemplates() ([]TemplateInfo, error) {
	entries, err := templatesFS.ReadDir("templates")
	if err != nil {
		return nil, err
	}
	var list []TemplateInfo
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		id := e.Name()
		data, err := fs.ReadFile(templatesFS, path.Join("templates", id, "linglong.yaml"))
		if err != nil {
			// 目录里没有 linglong.yaml 的模板跳过
			continue
		}
		list = append(list, TemplateInfo{ID: id, YAML: string(data)})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	return list, nil
}

// ApplyTemplate 把模板目录整体复制到指定的项目目录内（模板自带的源码骨架、
// 图标、desktop 等文件会一并带过去），返回项目目录绝对路径。
func (a *App) ApplyTemplate(templateID, projectDir string) (string, error) {
	src := path.Join("templates", templateID)
	if _, err := fs.Stat(templatesFS, src); err != nil {
		return "", fmt.Errorf("模板 %s 不存在", templateID)
	}
	dir, err := expandHome(projectDir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if err := copyEmbedDir(templatesFS, src, dir); err != nil {
		return "", err
	}
	return dir, nil
}

// copyEmbedDir 把嵌入文件系统 srcFS 里的 src 目录递归复制到本地磁盘 dst 目录。
func copyEmbedDir(srcFS fs.FS, src, dst string) error {
	return fs.WalkDir(srcFS, src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// embed 路径使用 "/" 分隔，去掉 src 前缀得到相对路径，再转成当前平台路径。
		rel := strings.TrimPrefix(strings.TrimPrefix(p, src), "/")
		target := filepath.Join(dst, filepath.FromSlash(rel))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := fs.ReadFile(srcFS, p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

// expandHome 展开一个 "~" 或 "~/..." 前缀为当前用户家目录，并做路径清理。
func expandHome(p string) (string, error) {
	if p == "" {
		return ".", nil
	}
	if p == "~" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return home, nil
	}
	if strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		p = filepath.Join(home, p[2:])
	}
	return filepath.Clean(p), nil
}

// RecentProject 一条最近打开/创建的项目记录。
// Name 为项目目录名；ID / Description 来自项目 linglong.yaml 的
// package.id / package.description，返回列表时现读，保证卡片信息与文件一致。
type RecentProject struct {
	Dir         string `json:"dir"`
	Name        string `json:"name"`
	ID          string `json:"id"`
	Description string `json:"description"`
	UpdatedAt   int64  `json:"updatedAt"`
}

const recentLimit = 10

// recentFilePathOverride 仅用于测试：把最近项目记录文件指到临时目录，
// 避免写入真实用户配置目录。
var recentFilePathOverride string

// recentFile 返回最近项目记录文件路径（~/.config/linglong-builder-desktop/recent.json）。
func recentFile() string {
	if recentFilePathOverride != "" {
		return recentFilePathOverride
	}
	if dir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(dir, "linglong-builder-desktop", "recent.json")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".linglong-builder-desktop", "recent.json")
}

func loadRecent() []RecentProject {
	data, err := os.ReadFile(recentFile())
	if err != nil {
		return nil
	}
	var list []RecentProject
	if json.Unmarshal(data, &list) != nil {
		return nil
	}
	return list
}

func saveRecent(list []RecentProject) {
	if dir := filepath.Dir(recentFile()); dir != "" {
		_ = os.MkdirAll(dir, 0o755)
	}
	data, _ := json.MarshalIndent(list, "", "  ")
	_ = os.WriteFile(recentFile(), data, 0o644)
}

// recordRecent 记录一次打开/创建的项目：去重后按最近使用时间排序，最多保留 recentLimit 条。
func recordRecent(dir string) {
	dir = filepath.Clean(dir)
	if dir == "." || dir == "" {
		return
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return
	}
	list := loadRecent()
	kept := make([]RecentProject, 0, len(list)+1)
	for _, r := range list {
		if r.Dir != dir {
			kept = append(kept, r)
		}
	}
	kept = append(kept, RecentProject{Dir: dir, Name: filepath.Base(dir), UpdatedAt: time.Now().Unix()})
	sort.Slice(kept, func(i, j int) bool { return kept[i].UpdatedAt > kept[j].UpdatedAt })
	if len(kept) > recentLimit {
		kept = kept[:recentLimit]
	}
	saveRecent(kept)
}

// ListRecentProjects 返回最近项目列表（过滤掉已不存在的目录，按最近使用时间倒序）。
// 每条记录都会现场读取项目 linglong.yaml 的 package.id / package.description，
// 供首页卡片展示「应用 ID / 应用介绍」；读取失败时这两项为空字符串。
func (a *App) ListRecentProjects() ([]RecentProject, error) {
	list := loadRecent()
	out := make([]RecentProject, 0, len(list))
	for _, r := range list {
		if info, err := os.Stat(r.Dir); err == nil && info.IsDir() {
			summary := readProjectSummary(r.Dir)
			r.ID = summary.ID
			r.Description = summary.Description
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	return out, nil
}

// CreateProject 在项目根目录 projectDir 下创建 <name> 子目录作为新项目。
// 校验项目名合法且不与现有目录重名，返回项目目录绝对路径。
func (a *App) CreateProject(projectDir, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("项目名不能为空")
	}
	if strings.ContainsAny(name, `/\`) {
		return "", fmt.Errorf("项目名不能包含 / 或 \\ 字符")
	}
	if name == "." || name == ".." {
		return "", fmt.Errorf("非法的项目名：%s", name)
	}
	root, err := expandHome(projectDir)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, name)
	if _, err := os.Stat(dir); err == nil {
		return "", fmt.Errorf("目录已存在：%s，请换一个项目名", dir)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	recordRecent(dir)
	return dir, nil
}

// ImportProject 把 Git 仓库克隆到项目根目录 projectDir 下的 <name> 子目录。
// name 可传空字符串，此时自动取 Git 地址最后一段作为项目名；也可自定义项目名。
// 克隆完成后若目录内没有 linglong.yaml，则把空模板（templates/empty）复制进去，
// 返回项目目录绝对路径并记入最近项目。
func (a *App) ImportProject(gitURL, projectDir, name string) (string, error) {
	gitURL = strings.TrimSpace(gitURL)
	if gitURL == "" {
		return "", fmt.Errorf("Git 地址不能为空")
	}
	if strings.HasPrefix(gitURL, "-") {
		return "", fmt.Errorf("非法的 Git 地址：%s", gitURL)
	}
	name = strings.TrimSpace(name)
	if name == "" {
		// 未指定项目名时从 Git 地址推断仓库名。
		name = repoNameFromURL(gitURL)
		if name == "" {
			return "", fmt.Errorf("无法从 Git 地址推断出项目名，请手动填写：%s", gitURL)
		}
	}
	if strings.ContainsAny(name, `/\`) {
		return "", fmt.Errorf("项目名不能包含 / 或 \\ 字符")
	}
	if name == "." || name == ".." {
		return "", fmt.Errorf("非法的项目名：%s", name)
	}
	root, err := expandHome(projectDir)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, name)
	if _, err := os.Stat(dir); err == nil {
		return "", fmt.Errorf("目录已存在：%s，请换一个保存位置", dir)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}
	out, err := runCommand("git", "clone", gitURL, dir)
	if err != nil {
		return "", fmt.Errorf("git clone 失败：%s", strings.TrimSpace(out))
	}
	// 仓库根目录缺少 linglong.yaml 时补一个空模板，保证克隆下来的项目可直接进入向导。
	if _, err := os.Stat(filepath.Join(dir, "linglong.yaml")); os.IsNotExist(err) {
		if _, err := a.ApplyTemplate("empty", dir); err != nil {
			return "", fmt.Errorf("仓库缺少 linglong.yaml，且复制空模板失败：%w", err)
		}
	}
	recordRecent(dir)
	return dir, nil
}

// repoNameFromURL 从 Git 地址推断仓库名：去掉查询串/片段与结尾的 ".git"，
// 取路径最后一段；兼容 scp 风格地址（git@host:org/repo.git）。
// 只有 host 没有路径段（如 https://example.com）时无法推断，返回空字符串。
func repoNameFromURL(u string) string {
	if i := strings.IndexAny(u, "?#"); i >= 0 {
		u = u[:i]
	}
	u = strings.TrimRight(u, "/")
	u = strings.TrimSuffix(u, ".git")

	var seg string
	if i := strings.Index(u, "://"); i >= 0 {
		// 标准 URL（http/https/ssh/git/file…）：取 host 之后的路径段。
		rest := u[i+3:]
		if j := strings.Index(rest, "/"); j >= 0 {
			seg = rest[j+1:]
		} else {
			return "" // host-only，没有路径段
		}
	} else if i := strings.Index(u, ":"); i >= 0 {
		// scp 风格 git@host:org/repo 或 git@host:repo。
		seg = u[i+1:]
	} else {
		// 本地路径：直接取最后一段。
		seg = u
	}
	if i := strings.LastIndex(seg, "/"); i >= 0 {
		seg = seg[i+1:]
	}
	seg = strings.TrimSpace(seg)
	if seg == "" || seg == "." || seg == ".." {
		return ""
	}
	return seg
}

// OpenProject 打开一个已存在的项目目录（目录内需有 linglong.yaml），返回绝对路径并记入最近项目。
func (a *App) OpenProject(dir string) (string, error) {
	dir, err := expandHome(dir)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(filepath.Join(dir, "linglong.yaml")); err != nil {
		return "", fmt.Errorf("目录中没有 linglong.yaml，不是有效的项目：%s", dir)
	}
	recordRecent(dir)
	return dir, nil
}

// OpenProjectDialog 弹出系统目录选择框让用户选择一个已有项目目录，
// 返回项目目录绝对路径；用户取消时返回空字符串。
// requireDesktop 判断当前运行环境是否为桌面版（有图形界面）。
// 以 -tags server 构建的服务端模式没有原生窗口，系统对话框不可用。
func requireDesktop() error {
	if application.System.IsServer() {
		return fmt.Errorf("当前为服务端模式（无图形界面），无法弹出系统目录选择框")
	}
	return nil
}

// dialogWindow 返回文件对话框应挂载的主窗口。正常 UI 调用时 Current 有值；
// 调试桥等无 IPC 上下文的调用退回第一个窗口，避免 GTK 拿到 NULL parent 后
// 只创建一个 1x1 的隐藏窗口、看起来像对话框没弹出来。
func (a *App) dialogWindow() application.Window {
	if w := a.app.Window.Current(); w != nil {
		return w
	}
	if windows := a.app.Window.GetAll(); len(windows) > 0 {
		return windows[0]
	}
	return nil
}

func (a *App) OpenProjectDialog() (string, error) {
	if a.app == nil {
		return "", fmt.Errorf("application 未初始化")
	}
	if err := requireDesktop(); err != nil {
		return "", err
	}
	dialog := a.app.Dialog.OpenFile().CanChooseDirectories(true)
	if w := a.dialogWindow(); w != nil {
		dialog = dialog.AttachToWindow(w)
	}
	dir, err := dialog.PromptForSingleSelection()
	if err != nil {
		return "", err
	}
	if dir == "" {
		return "", nil
	}
	return a.OpenProject(dir)
}

// ChooseDirectory 弹出系统目录选择框让用户选择一个目录（如新建项目的保存位置），
// 返回所选目录绝对路径；用户取消时返回空字符串。
func (a *App) ChooseDirectory() (string, error) {
	if a.app == nil {
		return "", fmt.Errorf("application 未初始化")
	}
	if err := requireDesktop(); err != nil {
		return "", err
	}
	dialog := a.app.Dialog.OpenFile().CanChooseDirectories(true)
	if w := a.dialogWindow(); w != nil {
		dialog = dialog.AttachToWindow(w)
	}
	dir, err := dialog.PromptForSingleSelection()
	if err != nil {
		return "", err
	}
	return dir, nil
}

// DirEntry 目录列表中的一项：Name 为子项名称，Path 为绝对路径，IsDir 标记是否目录。
type DirEntry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	IsDir bool   `json:"isDir"`
}

// RuntimeInfo 返回当前运行环境模式，供前端区分 desktop（桌面版）与 server（服务端模式）。
// 前端 runtime 的 System.IsDesktop() 在服务端模式下也会返回 true（因为 OS 是 linux），
// 因此需要这个显式查询来判断是否处于 headless 的服务端模式。
func (a *App) RuntimeInfo() (map[string]string, error) {
	mode := "desktop"
	if application.System.IsServer() {
		mode = "server"
	}
	return map[string]string{"mode": mode, "version": appVersion}, nil
}

// ListDirectory 列出目录 dir 下的一级子项，目录排在文件之前、各自按名称排序，
// 返回每项的绝对路径。用于服务端模式下的目录浏览（无系统对话框可用）。
// 隐藏条目（名称以 "." 开头，如 .cache、.config）会被过滤掉，避免浏览列表被无关目录占满。
// 入口以 expandHome 展开 "~"，并校验目标确实是一个可读目录。
func (a *App) ListDirectory(dir string) ([]DirEntry, error) {
	dir, err := expandHome(dir)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("无法访问目录：%w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("不是目录：%s", dir)
	}
	names, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("无法读取目录：%w", err)
	}
	// 目录与文件分开收集，目录始终排在文件前面。跳过隐藏条目（"." 开头）。
	var dirs, files []DirEntry
	for _, e := range names {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if !e.IsDir() {
			files = append(files, DirEntry{
				Name:  e.Name(),
				Path:  filepath.Join(dir, e.Name()),
				IsDir: false,
			})
			continue
		}
		dirs = append(dirs, DirEntry{
			Name:  e.Name(),
			Path:  filepath.Join(dir, e.Name()),
			IsDir: true,
		})
	}
	less := func(i, j int) bool {
		return strings.ToLower(dirs[i].Name) < strings.ToLower(dirs[j].Name)
	}
	sort.Slice(dirs, less)
	sort.Slice(files, func(i, j int) bool {
		return strings.ToLower(files[i].Name) < strings.ToLower(files[j].Name)
	})
	return append(dirs, files...), nil
}

// HasLinglongYaml 检查目录下是否存在 linglong.yaml。
// 服务端模式没有系统对话框，目录浏览弹窗在确认前用它校验所选目录是否为有效项目，
// 避免选中不含 linglong.yaml 的目录后静默失败。
func (a *App) HasLinglongYaml(dir string) (bool, error) {
	dir, err := expandHome(dir)
	if err != nil {
		return false, err
	}
	_, err = os.Stat(filepath.Join(dir, "linglong.yaml"))
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// ReadProject 读取项目目录中的 linglong.yaml 内容，供前端反向解析回表单。
func (a *App) ReadProject(dir string) (string, error) {
	dir, err := expandHome(dir)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(filepath.Join(dir, "linglong.yaml"))
	if err != nil {
		return "", fmt.Errorf("读取 linglong.yaml 失败：%w", err)
	}
	return string(data), nil
}

// ansiRe matches ANSI escape sequences: CSI sequences like ESC[2K / ESC[31m,
// and OSC sequences like ESC]...BEL. Progress lines also carry \r to redraw.
var ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)

// stripANSI removes ANSI escape sequences and normalizes carriage returns so
// raw terminal output is readable in a plain <pre> log.
func stripANSI(s string) string {
	s = ansiRe.ReplaceAllString(s, "")
	// Normalize CRLF first, then turn leftover \r (progress-line redraws) into
	// newlines so single progress updates appear on separate lines.
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

// App struct
//
// Wails v3 采用 service 模式：App 作为绑定到前端的服务，不保存运行时 ctx，
// 需要访问应用能力（事件、对话框）时通过依赖注入持有的 *application.App 引用。
type App struct {
	app *application.App

	// 调试事件接收器：仅 -tags debug 构建由调试桥设置，用于把事件同步推给
	// 浏览器调试端；生产构建保持 nil。
	debugMu   sync.RWMutex
	debugSink func(*application.CustomEvent)

	// 当前正在运行的「测试运行」进程（ll-builder run）：AI 试运行启动后不结束，
	// 需要能被 build / export / 手动停止中断，避免多个 ll-builder 抢同一个缓存目录。
	runMu      sync.Mutex
	runProc    *commandStream
	runDir     string
	runUnit    string
	runStart   time.Time
	runStopped bool // 当前/最近一次运行是否被 StopRun 主动终止
}

// logTail 保存最近的若干行输出（AI 试运行返回给模型的日志摘要用）。
type logTail struct {
	mu    sync.Mutex
	lines []string
	max   int
}

func newLogTail(max int) *logTail { return &logTail{max: max} }

func (t *logTail) add(line string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.lines = append(t.lines, line)
	if len(t.lines) > t.max {
		t.lines = t.lines[len(t.lines)-t.max:]
	}
}

func (t *logTail) string() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.Join(t.lines, "\n")
}

// NewApp creates a new App application struct
func NewApp(app *application.App) *App {
	return &App{app: app}
}

// setDebugEventSink 注册调试事件接收器（仅 -tags debug 的调试桥调用）。
func (a *App) setDebugEventSink(fn func(*application.CustomEvent)) {
	a.debugMu.Lock()
	a.debugSink = fn
	a.debugMu.Unlock()
}

// emit 统一发送后端事件：先推给调试桥（若已启用），再交给 Wails 原生通道。
// 调试桥通过 SSE 转发给浏览器，原生窗口仍走 Wails 自己的事件分发。
func (a *App) emit(name string, data ...any) {
	a.debugMu.RLock()
	sink := a.debugSink
	a.debugMu.RUnlock()
	if sink != nil {
		ev := &application.CustomEvent{Name: name}
		if len(data) == 1 {
			ev.Data = data[0]
		} else if len(data) > 1 {
			ev.Data = data
		}
		sink(ev)
	}
	a.app.Event.Emit(name, data...)
}

// runCommand runs a command and captures combined output.
func runCommand(name string, args ...string) (string, error) {
	return runCommandIn("", name, args...)
}

// runCommandIn runs a command with the given working directory.
func runCommandIn(dir, name string, args ...string) (string, error) {
	return runCommandInEnv(dir, nil, name, args...)
}

// runCommandInEnv runs a command with the given working directory and extra
// environment variables (appended to the current environment).
func runCommandInEnv(dir string, extraEnv []string, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	out := stripANSI(buf.String())
	if err != nil {
		return out, fmt.Errorf("%v: %s", err, strings.TrimSpace(out))
	}
	return out, nil
}

// runCommandStream 运行一条命令，把 stdout/stderr 逐行实时推送给前端
// （通过 cmdLogEvent 事件，payload 为 (logType, line)，已去除 ANSI 转义），
// 同时收集完整输出返回，调用方仍可用返回值兜底。logType 用于前端区分
// 构建 / 运行 / 导出日志。
func (a *App) runCommandStream(logType, dir string, extraEnv []string, name string, args ...string) (string, error) {
	cs, err := a.startCommandStream(logType, dir, extraEnv, name, args...)
	if err != nil {
		return "", err
	}
	err = cs.wait()
	out := cs.buf.string()
	if err != nil {
		return out, fmt.Errorf("%v: %s", err, strings.TrimSpace(out))
	}
	return out, nil
}

// commandStream 是一条已启动、正在流式输出的命令句柄。
type commandStream struct {
	cmd    *exec.Cmd
	buf    *logTail // 输出尾部（有上限，避免长跑应用吃满内存）
	exited chan struct{}
	err    error
	once   sync.Once
}

// wait 阻塞到命令退出并返回其错误（可被多个 goroutine 同时等待）。
func (cs *commandStream) wait() error {
	<-cs.exited
	return cs.err
}

// exitCode 返回退出码（被信号杀死时返回 -1）。
func (cs *commandStream) exitCode() int {
	err := cs.wait()
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -1
}

// 运行态管理：记录当前「测试运行」进程，供 stop 工具与 build/export 前的中断使用。

func (a *App) setRunProc(cs *commandStream, dir, unit string) {
	a.runMu.Lock()
	a.runProc = cs
	a.runDir = dir
	a.runUnit = unit
	a.runStart = time.Now()
	a.runStopped = false
	a.runMu.Unlock()
}

// runWasStopped 报告最近一次运行是否是被 StopRun 主动终止的（区分「自己崩溃」与
// 「用户/AI 主动停止」，避免把正常停止误报成启动失败）。
func (a *App) runWasStopped() bool {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	return a.runStopped
}

// currentRun 返回当前在跑的运行进程（没有则 nil）。
func (a *App) currentRun() *commandStream {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	return a.runProc
}

// clearRunProc 清除跟踪状态（进程自然退出后调用）。
func (a *App) clearRunProc(cs *commandStream) {
	a.runMu.Lock()
	if a.runProc == cs {
		a.runProc = nil
		a.runUnit = ""
	}
	a.runMu.Unlock()
}

// sweepRunProcesses 结束项目目录 dir 下残留的 `ll-builder run` 及其子孙进程
// （ll-box 容器进程）。ll-builder 会自己 setpgid 脱离进程组，只 kill(-pgid) 会漏，
// 所以按 /proc 精确匹配「命令行含 ll-builder run 且工作目录是本项目」的进程，
// 再连同其子孙一起结束，避免留下孤儿容器。
func (a *App) sweepRunProcesses(dir string) {
	// 玲珑容器里看不到宿主进程，宿主 unit 由 StopRun 通过 systemd 停止。
	if inLinglong() {
		return
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return
	}
	self := os.Getpid()
	cmdline := map[int]string{}
	ppid := map[int]int{}
	cwd := map[int]string{}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == self {
			continue
		}
		b, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
		if err != nil {
			continue
		}
		cmdline[pid] = strings.ReplaceAll(string(b), "\x00", " ")
		if st, err := os.ReadFile(filepath.Join("/proc", e.Name(), "stat")); err == nil {
			// stat 格式：pid (comm) state ppid ...，comm 可能含空格，按最后一个 ")" 切。
			if i := strings.LastIndex(string(st), ")"); i >= 0 {
				if f := strings.Fields(string(st)[i+1:]); len(f) > 1 {
					if v, err := strconv.Atoi(f[1]); err == nil {
						ppid[pid] = v
					}
				}
			}
		}
		if l, err := os.Readlink(filepath.Join("/proc", e.Name(), "cwd")); err == nil {
			cwd[pid] = l
		}
	}

	// 只匹配「可执行文件是 ll-builder、第一个参数是 run」且工作目录是本项目的进程：
	// 绝不按子串匹配（否则会误杀命令行里恰好出现这些字样的 shell/grep）。
	targets := map[int]bool{}
	for pid, cl := range cmdline {
		f := strings.Fields(cl)
		if len(f) < 2 || filepath.Base(f[0]) != "ll-builder" || f[1] != "run" {
			continue
		}
		if dir != "" && cwd[pid] != dir {
			continue
		}
		targets[pid] = true
	}
	// 连同子孙（ll-box、容器里的进程）一起结束。
	for changed := true; changed; {
		changed = false
		for pid, p := range ppid {
			if !targets[pid] && targets[p] && pid != self {
				targets[pid] = true
				changed = true
			}
		}
	}
	if len(targets) == 0 {
		return
	}
	for pid := range targets {
		_ = syscall.Kill(pid, syscall.SIGTERM)
	}
	time.Sleep(300 * time.Millisecond)
	for pid := range targets {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}

// StopRun 终止当前「测试运行」进程及其进程组；没有在跑时返回 nil。
func (a *App) StopRun() error {
	a.runMu.Lock()
	cs := a.runProc
	unit := a.runUnit
	dir := a.runDir
	a.runProc = nil
	a.runUnit = ""
	if cs != nil {
		a.runStopped = true
	}
	a.runMu.Unlock()
	if cs == nil {
		return nil
	}
	var stopErr error
	if unit != "" {
		// 玲珑模式下真正跑 ll-builder 的是宿主 unit，必须让宿主 systemd 停它；
		// 只 kill 容器里的 systemd-run 客户端不会结束 unit。
		stopErr = a.stopHostUnit(unit)
	}
	killProcessGroup(cs.cmd)
	if !inLinglong() {
		a.sweepRunProcesses(dir)
	}
	return stopErr
}

// maxStreamLines 是命令输出保留的尾部行数（够模型看结论，又不吃内存）。
const maxStreamLines = 2000

// startCommandStream 启动命令并立即返回句柄：输出逐行经 cmd:log 推送，同时记入
// 句柄缓冲区。命令在独立进程组里运行（Setpgid），便于「测试运行」这类常驻进程
// 被整组终止，不留下容器子进程。
func (a *App) startCommandStream(logType, dir string, extraEnv []string, name string, args ...string) (*commandStream, error) {
	cmd := exec.Command(name, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}

	cs := &commandStream{cmd: cmd, buf: newLogTail(maxStreamLines), exited: make(chan struct{})}
	var wg sync.WaitGroup
	filterChatter := inLinglong()
	consume := func(r io.Reader) {
		defer wg.Done()
		sc := bufio.NewScanner(r)
		sc.Split(splitLines)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			line := stripANSI(sc.Text())
			if filterChatter && isHostChatter(line) {
				continue
			}
			cs.buf.add(line)
			if a.app != nil {
				a.emit(cmdLogEvent, logType, line)
			}
		}
	}
	wg.Add(2)
	go consume(stdout)
	go consume(stderr)

	go func() {
		cs.err = cmd.Wait()
		wg.Wait()
		close(cs.exited)
	}()
	return cs, nil
}

// killProcessGroup 先 SIGTERM 整个进程组，3 秒内没退出再 SIGKILL。
func killProcessGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	pgid, err := syscall.Getpgid(cmd.Process.Pid)
	if err != nil {
		pgid = cmd.Process.Pid
	}
	_ = syscall.Kill(-pgid, syscall.SIGTERM)
	time.Sleep(300 * time.Millisecond)
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
}

// splitLines 同时按 \n 或 \r 切分行，使进度条用 \r 刷新的一帧也能实时推送，
// 而不是等到换行才一起输出。
func splitLines(data []byte, atEOF bool) (advance int, token []byte, err error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}
	if i := bytes.IndexAny(data, "\n\r"); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// CheckTool reports whether ll-builder is available and its version.
// Inside a Linyaps container it asks the host through systemd-run instead of
// looking at the container's PATH.
func (a *App) CheckTool() (map[string]any, error) {
	if inLinglong() {
		script, err := a.hostRunnerPath()
		if err != nil {
			return map[string]any{
				"available": false,
				"version":   "",
				"message":   "无法准备宿主执行脚本：" + err.Error(),
			}, nil
		}
		out, err := runCommand("systemd-run", "--user", "--wait", "--pipe", "--collect",
			"/bin/sh", script, "check")
		if err != nil {
			return map[string]any{
				"available": false,
				"version":   "",
				"message":   "无法通过宿主 systemd-run 调用 ll-builder：" + err.Error(),
			}, nil
		}
		ver := strings.TrimSpace(filterHostChatter(out))
		return map[string]any{
			"available": true,
			"version":   ver,
			"message":   "已通过宿主 systemd-run 找到 ll-builder",
		}, nil
	}
	path, err := exec.LookPath("ll-builder")
	if err != nil {
		return map[string]any{
			"available": false,
			"version":   "",
			"message":   "未找到 ll-builder，请先安装如意玲珑构建工具",
		}, nil
	}
	ver, _ := runCommand(path, "--version")
	return map[string]any{
		"available": true,
		"version":   strings.TrimSpace(ver),
		"message":   fmt.Sprintf("已找到 ll-builder：%s", path),
	}, nil
}

// HomeDir returns the current user's home directory so the frontend can build
// absolute paths instead of relying on a literal "~" prefix.
func (a *App) HomeDir() (string, error) {
	return os.UserHomeDir()
}

// SaveProject writes a linglong.yaml into the given project directory and
// returns the absolute path of the written file.
func (a *App) SaveProject(projectDir, content string) (string, error) {
	dir, err := expandHome(projectDir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	target := filepath.Join(dir, "linglong.yaml")
	if err := os.WriteFile(target, []byte(content), 0o644); err != nil {
		return "", err
	}
	return target, nil
}

// SaveProfile 将环境变量与前置命令合并成的 profile 内容写入项目目录的 profile 文件。
// profile 为空时删除已存在的 profile 文件，避免构建时把残留的旧 profile 拷贝进容器。
func (a *App) SaveProfile(projectDir, profile string) (string, error) {
	dir, err := expandHome(projectDir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	target := filepath.Join(dir, "profile")
	if strings.TrimSpace(profile) == "" {
		if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
			return "", err
		}
		return target, nil
	}
	if err := os.WriteFile(target, []byte(profile), 0o644); err != nil {
		return "", err
	}
	return target, nil
}

// OpenProjectDir 用系统默认文件管理器打开项目目录（导出成功后调用）。
func (a *App) OpenProjectDir(projectDir string) (string, error) {
	dir, err := expandHome(projectDir)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return "", fmt.Errorf("项目目录不存在: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("项目路径不是目录: %s", dir)
	}
	if inLinglong() {
		script, err := a.hostRunnerPath()
		if err != nil {
			return "", err
		}
		if _, err := runCommand("systemd-run", "--user", "--wait", "--pipe", "--collect",
			"/bin/sh", script, "open", dir); err != nil {
			return "", fmt.Errorf("打开目录失败（宿主 systemd-run）: %w", err)
		}
		return dir, nil
	}
	if _, err := runCommand("xdg-open", dir); err != nil {
		return "", fmt.Errorf("打开目录失败（需要系统文件管理器）: %w", err)
	}
	return dir, nil
}

// RevealProjectFile 用系统默认文件管理器打开项目目录，并选中 linglong.yaml。
// 走 freedesktop 的 FileManager1.ShowItems（Nautilus/Dolphin/Nemo/Thunar 等
// 主流文件管理器都实现）；接口不可用时退化为只打开目录。
func (a *App) RevealProjectFile(projectDir string) (string, error) {
	dir, err := expandHome(projectDir)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return "", fmt.Errorf("项目目录不存在: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("项目路径不是目录: %s", dir)
	}
	target := filepath.Join(dir, "linglong.yaml")
	if _, err := os.Stat(target); err != nil {
		return "", fmt.Errorf("项目目录缺少 linglong.yaml: %w", err)
	}
	uri := fileURI(target)
	if inLinglong() {
		script, err := a.hostRunnerPath()
		if err != nil {
			return "", err
		}
		if _, err := runCommand("systemd-run", "--user", "--wait", "--pipe", "--collect",
			"/bin/sh", script, "open", dir, uri); err != nil {
			return "", fmt.Errorf("打开目录失败（宿主 systemd-run）: %w", err)
		}
		return target, nil
	}
	if err := showInFileManager(dir, uri); err != nil {
		return "", err
	}
	return target, nil
}

// showInFileManager 让默认文件管理器打开 dir 并选中 uri 指向的条目；
// FileManager1 不可用时退化为 xdg-open 打开目录（不选中文件）。
func showInFileManager(dir, uri string) error {
	if err := callFileManagerShowItems(uri); err == nil {
		return nil
	}
	if _, err := runCommand("xdg-open", dir); err != nil {
		return fmt.Errorf("打开目录失败（需要系统文件管理器）: %w", err)
	}
	return nil
}

// callFileManagerShowItems 通过 D-Bus 调用 FileManager1.ShowItems。
// startupID 传空串表示由文件管理器自行决定如何激活窗口。
func callFileManagerShowItems(uris ...string) error {
	if strings.TrimSpace(os.Getenv("DBUS_SESSION_BUS_ADDRESS")) == "" {
		return errors.New("未找到 D-Bus 会话总线")
	}
	conn, err := dbus.SessionBus()
	if err != nil {
		return fmt.Errorf("连接 D-Bus 会话总线失败: %w", err)
	}
	obj := conn.Object("org.freedesktop.FileManager1", "/org/freedesktop/FileManager1")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	call := obj.CallWithContext(ctx, "org.freedesktop.FileManager1.ShowItems", 0, uris, "")
	if call.Err != nil {
		return fmt.Errorf("文件管理器不支持 ShowItems: %w", call.Err)
	}
	return nil
}

// fileURI 把本地绝对路径转成 file:// URI（路径中的空格、中文等会被转义）。
func fileURI(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = p
	}
	return (&url.URL{Scheme: "file", Path: abs}).String()
}

// Build writes linglong.yaml to the project dir and runs `ll-builder build -f linglong.yaml`.
// debug 为 true 时注入调试环境变量（回溯与调试日志）。输出通过 cmd:log 事件实时推送。
func (a *App) Build(projectDir, content string, debug bool) (string, error) {
	target, err := a.SaveProject(projectDir, content)
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(target)
	cmd, err := a.builderCommand("build", dir, debug, "build", filepath.Base(target))
	if err != nil {
		return "", err
	}
	return a.runCommandStream("build", cmd.dir, debugEnv(debug), cmd.name, cmd.args...)
}

// Export writes linglong.yaml and runs `ll-builder export`.
// icon is optional (passed to --icon when non-empty).
// debug 为 true 时注入调试环境变量（回溯与调试日志）。输出通过 cmd:log 事件实时推送。
func (a *App) Export(projectDir, content string, debug bool) (string, error) {
	target, err := a.SaveProject(projectDir, content)
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(target)
	cmd, err := a.builderCommand("export", dir, debug, "export", filepath.Base(target))
	if err != nil {
		return "", err
	}
	return a.runCommandStream("export", cmd.dir, debugEnv(debug), cmd.name, cmd.args...)
}

// Run writes linglong.yaml and runs `ll-builder run` to test the application.
// debug 为 true 时注入调试环境变量（回溯与调试日志）。输出通过 cmd:log 事件实时推送。
func (a *App) Run(projectDir, content string, debug bool) (string, error) {
	target, err := a.SaveProject(projectDir, content)
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(target)
	if a.currentRun() != nil {
		return "", fmt.Errorf("已有应用正在运行，请先停止")
	}
	cmd, err := a.builderCommand("run", dir, debug, "run", filepath.Base(target))
	if err != nil {
		return "", err
	}
	cs, err := a.startCommandStream("run", cmd.dir, debugEnv(debug), cmd.name, cmd.args...)
	if err != nil {
		return "", err
	}
	a.setRunProc(cs, dir, cmd.unit)
	go func() {
		code := cs.exitCode()
		stopped := a.runWasStopped()
		a.clearRunProc(cs)
		msg := ""
		if stopped {
			msg = "已停止"
		}
		if a.app != nil {
			a.emit(runExitEvent, code, msg)
		}
	}()
	err = cs.wait()
	out := cs.buf.string()
	if err != nil {
		return out, fmt.Errorf("%v: %s", err, strings.TrimSpace(out))
	}
	return out, nil
}
