package main

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// hostRunnerScript 是宿主侧的固定执行入口。它必须放在宿主与容器共享的
// $HOME 下，不能在 $PREFIX 里（容器路径在宿主上不存在）。
//
//go:embed packaging/linglong/host-run.sh
var hostRunnerScript string

const (
	hostRunnerDirName  = "linglong-builder-desktop"
	hostRunnerFileName = "host-run.sh"
)

// inLinglong 通过 LINGLONG_APPID 判断当前进程是否运行在玲珑容器里。
// ll-cli / ll-builder 会为每个应用进程注入该变量；普通桌面启动时为空。
func inLinglong() bool {
	return strings.TrimSpace(os.Getenv("LINGLONG_APPID")) != ""
}

// hostDataDir 返回宿主可见的数据目录：优先 XDG_DATA_HOME，但必须落在共享的
// $HOME 下（容器里的 /var 等目录与宿主不共享，写进去宿主看不到）。
func hostDataDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("无法获取家目录：%w", err)
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" && filepath.IsAbs(xdg) {
		if rel, err := filepath.Rel(home, xdg); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return filepath.Join(xdg, hostRunnerDirName), nil
		}
	}
	return filepath.Join(home, ".local", "share", hostRunnerDirName), nil
}

// hostRunnerPath 把 host-run.sh 释放到共享的 $HOME 并返回宿主可见的路径。
// 内容变化时覆盖写入（应用升级后脚本也会更新）。
func (a *App) hostRunnerPath() (string, error) {
	dir, err := hostDataDir()
	if err != nil {
		return "", err
	}
	p := filepath.Join(dir, hostRunnerFileName)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", fmt.Errorf("创建宿主执行目录失败：%w", err)
	}
	if old, err := os.ReadFile(p); err != nil || string(old) != hostRunnerScript {
		if err := os.WriteFile(p, []byte(hostRunnerScript), 0o755); err != nil {
			return "", fmt.Errorf("释放宿主执行脚本失败：%w", err)
		}
	}
	if err := os.Chmod(p, 0o755); err != nil {
		return "", fmt.Errorf("设置宿主执行脚本权限失败：%w", err)
	}
	return p, nil
}

// builderCommand 描述一条要执行的构建命令。
type builderCommand struct {
	name string   // 可执行文件：普通桌面是 ll-builder，玲珑里是 systemd-run
	args []string // 参数
	dir  string   // 工作目录；玲珑模式下为空，由 host-run.sh 自己 cd
	unit string   // 玲珑模式下的 transient unit 名（用于停止）
}

// hostEnvPassthrough 是需要显式传进宿主 unit 的环境变量。
//
// systemd-run 启动的 transient unit 不会继承调用方的环境，只继承 systemd
// user manager 启动时的环境；GUI/代理相关的变量在容器里存在、在 manager
// 里可能没有，必须用 --setenv 显式传过去。
//
// 故意不含 XAUTHORITY：容器里的值形如 /run/linglong/Xauthority，宿主上
// 不存在；host-run.sh 会改用宿主家目录的 .Xauthority。
var hostEnvPassthrough = []string{
	"DISPLAY",
	"WAYLAND_DISPLAY",
	"XDG_SESSION_TYPE",
	"XDG_CURRENT_DESKTOP",
	"QT_QPA_PLATFORM",
	"GDK_BACKEND",
	"PULSE_SERVER",
	"LANG",
	"LC_ALL",
	"LC_CTYPE",
	"LC_MESSAGES",
	"http_proxy",
	"https_proxy",
	"no_proxy",
	"HTTP_PROXY",
	"HTTPS_PROXY",
	"NO_PROXY",
}

// newUnitName 生成一个合法的 systemd unit 名。
func newUnitName(kind string) string {
	return fmt.Sprintf("llbuilder-%s-%d-%d", kind, os.Getpid(), time.Now().UnixNano()%1_000_000)
}

// builderCommand 按运行环境生成构建/导出/试运行命令。
//
// 普通桌面：直接调用 PATH 里的 ll-builder。
// 玲珑容器：用 systemd-run --user 把命令交给宿主的 systemd user manager 执行，
// 因为容器里既没有 ll-builder，也没有 /var/lib/linglong。
func (a *App) builderCommand(kind, dir string, debug bool, sub, file string, extra ...string) (builderCommand, error) {
	if !inLinglong() {
		args := []string{sub, "-f", file}
		args = append(args, extra...)
		return builderCommand{name: "ll-builder", args: args, dir: dir}, nil
	}

	script, err := a.hostRunnerPath()
	if err != nil {
		return builderCommand{}, err
	}
	debugFlag := "0"
	if debug {
		debugFlag = "1"
	}
	unit := newUnitName(kind)
	args := []string{
		"--user", "--wait", "--pipe", "--collect",
		"--unit=" + unit,
	}
	for _, key := range hostEnvPassthrough {
		if v := os.Getenv(key); v != "" {
			args = append(args, "--setenv="+key+"="+v)
		}
	}
	args = append(args, "/bin/sh", script, sub, dir, file, debugFlag)
	if len(extra) > 0 {
		args = append(args, "--")
		args = append(args, extra...)
	}
	return builderCommand{name: "systemd-run", args: args, unit: unit}, nil
}

// stopHostUnit 通过宿主 systemd 停止一个 transient unit。
func (a *App) stopHostUnit(unit string) error {
	if unit == "" {
		return nil
	}
	script, err := a.hostRunnerPath()
	if err != nil {
		return err
	}
	out, err := runCommand("systemd-run", hostUnitStopArgs(script, unit)...)
	if err != nil {
		return fmt.Errorf("停止宿主 unit %s 失败：%v: %s", unit, err, strings.TrimSpace(filterHostChatter(out)))
	}
	return nil
}

// hostUnitStopArgs 是 host-run.sh stop 的参数形式，StopRun 也直接复用它。
func hostUnitStopArgs(script, unit string) []string {
	return []string{"--user", "--wait", "--pipe", "--collect", "/bin/sh", script, "stop", unit}
}

// filterHostChatter 去掉 systemd-run --pipe 自己打印的状态行，只保留命令输出。
func filterHostChatter(s string) string {
	lines := strings.Split(s, "\n")
	out := lines[:0]
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "Running as unit:") ||
			strings.HasPrefix(t, "Finished with result:") ||
			strings.HasPrefix(t, "Main processes terminated with:") ||
			strings.HasPrefix(t, "Service runtime:") ||
			strings.HasPrefix(t, "CPU time consumed:") ||
			strings.HasPrefix(t, "Memory peak:") ||
			strings.HasPrefix(t, "Memory swap peak:") {
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// isHostChatter 判断一行是否 systemd-run 的状态输出（流式日志里逐行过滤）。
func isHostChatter(line string) bool {
	t := strings.TrimSpace(line)
	return strings.HasPrefix(t, "Running as unit:") ||
		strings.HasPrefix(t, "Finished with result:") ||
		strings.HasPrefix(t, "Main processes terminated with:") ||
		strings.HasPrefix(t, "Service runtime:") ||
		strings.HasPrefix(t, "CPU time consumed:") ||
		strings.HasPrefix(t, "Memory peak:") ||
		strings.HasPrefix(t, "Memory swap peak:")
}
