//go:build e2e

package e2e

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

var callSeq atomic.Uint64

// testApp is a debug-bridge or server-mode process started for one test.
type testApp struct {
	baseURL     string
	home        string
	projectRoot string
	fakeLog     string
	systemdLog  string
	logPath     string

	cmd     *exec.Cmd
	done    chan struct{}
	waitErr error
	client  *http.Client
	logFile *os.File
}

type appEvent struct {
	Name string          `json:"name"`
	Data json.RawMessage `json:"data"`
}

func startDebugApp(t *testing.T) *testApp {
	t.Helper()
	return startApp(t, "debug", false)
}

func startDebugAppLinglong(t *testing.T) *testApp {
	t.Helper()
	return startApp(t, "debug", true)
}

func startServerApp(t *testing.T) *testApp {
	t.Helper()
	return startApp(t, "server", false)
}

func startServerAppLinglong(t *testing.T) *testApp {
	t.Helper()
	return startApp(t, "server", true)
}

func startApp(t *testing.T, kind string, linglong bool) *testApp {
	t.Helper()

	binEnv := "E2E_APP_BIN"
	if kind == "server" {
		binEnv = "E2E_SERVER_BIN"
	}
	bin := os.Getenv(binEnv)
	if bin == "" {
		t.Skipf("%s 未设置；请通过 scripts/e2e-%s.sh 运行", binEnv, kind)
	}
	if kind == "debug" && os.Getenv("DISPLAY") == "" {
		t.Skip("DISPLAY 未设置；请在 xvfb-run 或 scripts/e2e-debug.sh 下运行")
	}
	if _, err := os.Stat(bin); err != nil {
		t.Fatalf("%s=%s 不可用：%v", binEnv, bin, err)
	}

	root := repoRoot(t)
	home, err := os.MkdirTemp("", "lbd-e2e-")
	if err != nil {
		t.Fatalf("创建临时 HOME：%v", err)
	}
	t.Cleanup(func() {
		// Real ll-builder can leave root-owned overlay files behind; do not turn
		// a successful test into a failure just because /tmp cannot be removed.
		if err := os.RemoveAll(home); err != nil {
			t.Logf("清理临时 HOME 失败（可忽略）：%v", err)
		}
	})
	projectRoot := filepath.Join(home, "linglong-projects")
	for _, dir := range []string{
		projectRoot,
		filepath.Join(home, ".config"),
		filepath.Join(home, ".local", "share"),
		filepath.Join(home, ".cache"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("创建临时目录 %s：%v", dir, err)
		}
	}

	port := freePort(t)
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	logPath := filepath.Join(home, "app.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatalf("创建应用日志：%v", err)
	}

	fakeLog := filepath.Join(home, "fake.log")
	systemdLog := filepath.Join(home, "systemd-run.log")
	if err := os.WriteFile(systemdLog, nil, 0o644); err != nil {
		t.Fatalf("创建 systemd-run 日志：%v", err)
	}
	env := envWith(os.Environ(),
		"HOME="+home,
		"XDG_CONFIG_HOME="+filepath.Join(home, ".config"),
		"XDG_DATA_HOME="+filepath.Join(home, ".local", "share"),
		"XDG_CACHE_HOME="+filepath.Join(home, ".cache"),
		"FAKE_LL_LOG="+fakeLog,
		"FAKE_SYSTEMD_LOG="+systemdLog,
	)
	if linglong {
		env = envWith(env, "LINGLONG_APPID=cn.org.linyaps.builder.desktop")
	} else {
		env = envWith(env, "LINGLONG_APPID=")
	}
	if kind == "debug" {
		env = envWith(env,
			"LLBUILDER_DEBUG_BRIDGE=1",
			"LLBUILDER_DEBUG_BRIDGE_PORT="+strconv.Itoa(port),
			"GTK_A11Y=none",
			"NO_AT_BRIDGE=1",
		)
	} else {
		env = envWith(env,
			"WAILS_SERVER_HOST=127.0.0.1",
			"WAILS_SERVER_PORT="+strconv.Itoa(port),
		)
	}

	useRealBuilder := kind == "debug" && os.Getenv("E2E_REAL_LL_BUILDER") == "1"
	if !useRealBuilder {
		env = envWith(env, "PATH="+filepath.Join(root, "e2e", "fixtures")+string(os.PathListSeparator)+os.Getenv("PATH"))
	}

	cmd := exec.Command(bin)
	cmd.Dir = root
	cmd.Env = env
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	// Put the app in its own process group so WebKit/GTK children are cleaned up too.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	if err := cmd.Start(); err != nil {
		logFile.Close()
		t.Fatalf("启动 %s：%v", bin, err)
	}

	app := &testApp{
		baseURL:     baseURL,
		home:        home,
		projectRoot: projectRoot,
		fakeLog:     fakeLog,
		systemdLog:  systemdLog,
		logPath:     logPath,
		cmd:         cmd,
		done:        make(chan struct{}),
		client:      &http.Client{Timeout: 10 * time.Second},
		logFile:     logFile,
	}
	go func() {
		app.waitErr = cmd.Wait()
		close(app.done)
	}()

	t.Cleanup(func() {
		app.stop()
		_ = logFile.Close()
		if t.Failed() {
			t.Logf("应用输出（%s）：\n%s", logPath, app.tailLog(120))
		}
	})

	app.waitHealthy(t)
	return app
}

func (a *testApp) stop() {
	if a.cmd.Process != nil {
		// Negative pid sends the signal to the whole process group.
		_ = syscall.Kill(-a.cmd.Process.Pid, syscall.SIGTERM)
	}
	select {
	case <-a.done:
	case <-time.After(5 * time.Second):
		if a.cmd.Process != nil {
			_ = syscall.Kill(-a.cmd.Process.Pid, syscall.SIGKILL)
		}
		<-a.done
	}
}

func (a *testApp) waitHealthy(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(25 * time.Second)
	for {
		select {
		case <-a.done:
			t.Fatalf("应用提前退出（%v）：\n%s", a.waitErr, a.tailLog(80))
		default:
		}

		resp, err := a.client.Get(a.baseURL + "/health")
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待 %s/health 超时：\n%s", a.baseURL, a.tailLog(80))
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (a *testApp) health() error {
	resp, err := a.client.Get(a.baseURL + "/health")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health HTTP %d", resp.StatusCode)
	}
	return nil
}

func (a *testApp) tailLog(lines int) string {
	data, err := os.ReadFile(a.logPath)
	if err != nil {
		return "(读取日志失败: " + err.Error() + ")"
	}
	parts := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(parts) > lines {
		parts = parts[len(parts)-lines:]
	}
	return strings.Join(parts, "\n")
}

func (a *testApp) readFakeLog(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(a.fakeLog)
	if err != nil {
		t.Fatalf("读取 fake ll-builder 日志：%v", err)
	}
	return string(data)
}

func (a *testApp) readSystemdLog(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(a.systemdLog)
	if err != nil {
		t.Fatalf("读取 fake systemd-run 日志：%v", err)
	}
	return string(data)
}

// assertBridgeMode checks which side of the packaging boundary handled the
// command: plain desktop calls ll-builder directly, while the Linglong package
// must go through systemd-run -> host-run.sh.
func (a *testApp) assertBridgeMode(t *testing.T, mode, action, dir string) {
	t.Helper()
	if mode == "host" {
		if got := strings.TrimSpace(a.readSystemdLog(t)); got != "" {
			t.Fatalf("非玲珑模式不应调用 systemd-run，实际：\n%s", got)
		}
		return
	}
	log := a.readSystemdLog(t)
	want := []string{"host-run.sh", action}
	if dir != "" {
		want = append(want, dir)
	}
	for _, item := range want {
		if !strings.Contains(log, item) {
			t.Fatalf("玲珑模式 systemd-run 日志缺少 %q：\n%s", item, log)
		}
	}
}

// call invokes a Wails-bound method via the debug bridge HTTP transport.
func (a *testApp) call(t *testing.T, method string, args ...any) json.RawMessage {
	t.Helper()
	raw, err := a.callRaw(a.client, method, args...)
	if err != nil {
		t.Fatalf("调用 %s：%v", method, err)
	}
	return raw
}

func (a *testApp) callString(t *testing.T, method string, args ...any) string {
	t.Helper()
	raw := a.call(t, method, args...)
	// Wails returns JSON for structured results, but writes plain text for
	// string results (paths, YAML, command output).
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return string(raw)
}

func (a *testApp) callRaw(client *http.Client, method string, args ...any) (json.RawMessage, error) {
	if args == nil {
		args = []any{}
	}
	payload := map[string]any{
		"object": 0,
		"method": 0,
		"args": map[string]any{
			"call-id":    fmt.Sprintf("e2e-%d", callSeq.Add(1)),
			"methodName": "main.App." + method,
			"args":       args,
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, a.baseURL+"/wails/runtime", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	return data, nil
}

func decodeJSON[T any](t *testing.T, raw json.RawMessage) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("解析 JSON %s：%v", raw, err)
	}
	return v
}

// events subscribes to the debug bridge SSE stream. Call close when done.
func (a *testApp) events(t *testing.T) *eventStream {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.baseURL+"/wails/events", nil)
	if err != nil {
		cancel()
		t.Fatalf("创建事件请求：%v", err)
	}
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		cancel()
		t.Fatalf("订阅事件流：%v", err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		cancel()
		t.Fatalf("订阅事件流：HTTP %d", resp.StatusCode)
	}

	s := &eventStream{ch: make(chan appEvent, 64), cancel: cancel}
	go func() {
		defer resp.Body.Close()
		defer close(s.ch)
		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 64*1024), 1024*1024)
		for scanner.Scan() {
			line := scanner.Text()
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			var ev appEvent
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev); err != nil {
				continue
			}
			select {
			case s.ch <- ev:
			default:
				// A slow test must not block the bridge's SSE writer.
			}
		}
	}()
	return s
}

type eventStream struct {
	ch     chan appEvent
	cancel context.CancelFunc
}

func (s *eventStream) close() {
	s.cancel()
}

func (s *eventStream) wait(t *testing.T, name string, timeout time.Duration) appEvent {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case ev, ok := <-s.ch:
			if !ok {
				t.Fatalf("事件流已关闭，等待 %q 失败", name)
			}
			if ev.Name == name {
				return ev
			}
		case <-timer.C:
			t.Fatalf("等待事件 %q 超时", name)
		}
	}
}

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("获取工作目录：%v", err)
	}
	root := filepath.Dir(wd)
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("无法定位仓库根目录（%s）：%v", root, err)
	}
	return root
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("申请空闲端口：%v", err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func envWith(base []string, kv ...string) []string {
	replaced := make(map[string]bool, len(kv))
	for _, item := range kv {
		replaced[strings.SplitN(item, "=", 2)[0]] = true
	}
	out := make([]string, 0, len(base)+len(kv))
	for _, item := range base {
		key := strings.SplitN(item, "=", 2)[0]
		if !replaced[key] {
			out = append(out, item)
		}
	}
	return append(out, kv...)
}
