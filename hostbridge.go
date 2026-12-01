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

// hostRunnerRelPath 是 host-run.sh 在 $HOME 下的相对路径。
const hostRunnerRelPath = ".local/share/linglong-builder-desktop/host-run.sh"

// inLinglong 通过 LINGLONG_APPID 判断当前进程是否运行在玲珑容器里。
// ll-cli / ll-builder 会为每个应用进程注入该变量；普通桌面启动时为空。
func inLinglong() bool {
	return strings.TrimSpace(os.Getenv("LINGLONG_APPID")) != ""
}

// hostRunnerPath 把 host-run.sh 释放到共享的 $HOME 并返回宿主可见的路径。
// 内容变化时覆盖写入（应用升级后脚本也会更新）。
func (a *App) hostRunnerPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("无法获取家目录：%w", err)
	}
	p := filepath.Join(home, filepath.FromSlash(hostRunnerRelPath))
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
		"/bin/sh", script, sub, dir, file, debugFlag,
	}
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
