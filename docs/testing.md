# 自动化测试

测试按“越往下越接近真实桌面、越慢”分层。默认 PR 只跑 L0–L2；L3–L5 放在夜间或手动回归，避免每个提交都下载镜像、弹 GTK 对话框。

| 层 | 范围 | 依赖 | 典型耗时 | 何时跑 |
| --- | --- | --- | --- | --- |
| L0 | Go 单元测试 / 纯逻辑 | Go | 秒级 | 每次提交 |
| L1 | `-tags debug` 调试桥 HTTP + SSE 契约 | Xvfb、GTK4/WebKitGTK | 10–20s | 每次 PR |
| L2 | 调试桥 + 浏览器 UI 冒烟 | L1 + Node + Chrome | 30–60s | 每次 PR |
| L3 | `-tags server` headless smoke | Go、无 GTK | 5–10s | PR 可选 / 夜间 |
| L4 | 真实 `ll-builder` 构建 + 导出 | 网络、真实 ll-builder | 数分钟起 | 夜间 / 手动 |
| L5 | GTK 文件对话框 / GSettings schema | Xvfb + 私有 DBus | 10s 左右 | 夜间 / 手动 |

## 运行环境矩阵

同一个二进制有两种运行形态，L1/L2/L3 都会各跑一遍：

| 模式 | 识别方式 | 构建命令走向 |
| --- | --- | --- |
| 普通桌面（host） | `LINGLONG_APPID` 为空 | 直接调用 `PATH` 里的 `ll-builder` |
| 玲珑包（linglong） | `LINGLONG_APPID` 非空 | `systemd-run --user` → `host-run.sh` → 宿主 `ll-builder` |

玲珑包模式不会真的启动 systemd：测试在 `PATH` 里放一个 fake `systemd-run`，它记录参数后执行真实的 `host-run.sh`，因此既能断言走了宿主桥，也能继续验证参数、cwd 和调试环境变量。L4 的真实 `ll-builder` 目前只跑 host 模式；真实容器内构建属于手工验证，见 [linglong-packaging.md](linglong-packaging.md)。

## 虚拟屏幕

需要 GTK 的脚本**默认总是启动私有 Xvfb**，即使当前 shell 已有 `DISPLAY=:0`，也不会把测试窗口弹到真实桌面：

```bash
bash scripts/e2e-debug.sh   # 自动找空闲 display，启动 Xvfb
bash scripts/e2e-real.sh    # 同上
bash scripts/e2e-dialog.sh  # xvfb-run -a + dbus-run-session
```

需要在本机真实桌面上观察窗口时，显式设置 `E2E_USE_REAL_DISPLAY=1` 复用当前 `DISPLAY`。L5 始终使用 `xvfb-run`，避免 DDE/portal 干扰。

## 快速命令

```bash
# L0：先构建嵌入用的 frontend/dist，再跑 Go 测试
task test
# 或
(cd frontend && npm run build) && go test ./...

# L1 + L2
task test:integration
# 只跑其中一层
task test:contract
task test:ui

# L3
task test:server

# L4 / L5（慢，默认不进入 PR）
task test:real
task test:dialog

# L3 + L4 + L5
task test:nightly
```

也可以直接执行脚本：

```bash
bash scripts/e2e-debug.sh
bash scripts/e2e-server.sh
bash scripts/e2e-real.sh
bash scripts/e2e-dialog.sh
```

## L1：调试桥契约测试

入口是 [e2e/debug_bridge_test.go](../e2e/debug_bridge_test.go)，测试框架只依赖 Go 标准库：

1. `scripts/e2e-debug.sh` 先构建 `frontend/dist`，再 `go build -tags debug`；
2. 测试在临时 `HOME` 下启动桌面二进制，调试桥监听随机 `127.0.0.1` 端口；
3. 通过 `POST /wails/runtime` 按 `methodName` 调用 `main.App.*`，不依赖 FNV 绑定 ID；
4. 通过 `GET /wails/events` 断言 `cmd:log`、`run:exit` 等 SSE 事件；
5. 用 [e2e/fixtures/ll-builder](../e2e/fixtures/ll-builder) 冒充 `ll-builder`，记录 cwd、参数和调试环境变量；
6. 玲珑包模式额外注入 `LINGLONG_APPID` 和 [e2e/fixtures/systemd-run](../e2e/fixtures/systemd-run)，断言命令经过 `host-run.sh`。

覆盖点：

- `RuntimeInfo` 返回 `mode=desktop`；
- `CheckTool` 能发现 fake builder；
- 模板列表、创建项目、复制模板、读取/打开项目、最近项目；
- 构建输出与 SSE、调试环境变量 `LINYAPS_BACKTRACE` / `LINYAPS_LOG_LEVEL`；
- 测试运行与 `run:exit`；
- 导出、profile 落盘；
- host 模式不出现 `systemd-run`，linglong 模式每个动作都出现 `host-run.sh`。

测试会使用临时 `HOME`、`XDG_*`，不会写入真实用户配置。失败时会打印应用日志尾部。

## L2：浏览器 UI 冒烟

入口是 [frontend/e2e/wizard.test.mjs](../frontend/e2e/wizard.test.mjs)。这里刻意没有用完整的 `@playwright/test`：

- 用 Node 24 自带的 `node:test` 做 runner；
- 用 `playwright-core` 驱动浏览器，但不下载 Chromium；
- 复用系统 Chrome，或 `agent-browser` 已经下载的 `~/.agent-browser/browsers/*/chrome`；
- 需要时用 `CHROME_PATH` 指定浏览器。

`scripts/e2e-debug.sh` 会按模式各启动一次调试桥实例，再分别设置：

```text
E2E_MODE=host|linglong
E2E_URL=http://127.0.0.1:<port>
E2E_PROJECT_ROOT=<当前模式临时 HOME>/linglong-projects
E2E_FAKE_LOG=<当前模式 fake builder 日志>
E2E_SYSTEMD_LOG=<当前模式 fake systemd-run 日志>
CHROME_PATH=<系统 Chrome 或 agent-browser 缓存>
```

脚本对 host、linglong 各启动一次应用，各自使用独立的临时 `HOME`，所以同一个项目名不会互相覆盖。流程：

```text
首页 → 新建项目 → 填项目名 → 创建
→ 改描述并等待 400ms 自动保存 → 读 linglong.yaml
→ 下一步 ×2 → 构建 → 下一步
→ 测试运行 → 导出解锁 → 导出
→ 首页 → 最近项目卡片（名称/应用 ID/描述）
```

失败时截图写到 `E2E_ARTIFACTS`（脚本里按模式分目录）。`E2E_UI_MODES` 可限制只跑一种模式，例如 `E2E_UI_MODES=host`。

## L3：server 模式 smoke

入口是 [e2e/server_test.go](../e2e/server_test.go)，构建命令是 `go build -tags server`。

- 不需要 `DISPLAY`、GTK、Xvfb；
- 验证 `RuntimeInfo` 返回 `mode=server`；
- 走同一套 `/wails/runtime` HTTP 调用；
- 覆盖目录浏览、创建项目、模板、构建、导出；
- 同样跑 host / linglong 两种模式，并用 fake `systemd-run` 断言宿主桥。

它不替代 L1：`server` 是独立的无头实现，不包含真实 GTK 窗口和桌面对话框代码。

## L4：真实 ll-builder 夜间回归

入口是 [e2e/real_test.go](../e2e/real_test.go)，默认跳过。

```bash
E2E_REAL_LL_BUILDER=1 bash scripts/e2e-real.sh
```

- 不注入 fake builder，直接使用 `PATH` 里的 `ll-builder`；
- 只跑普通桌面（host）模式；真实玲珑包内构建需要容器，见 [linglong-packaging.md](linglong-packaging.md)；
- 用空模板创建项目，执行真实 `build` 和 `export`；
- 检查项目目录下生成的 `.uab` 非空；
- 可能下载 base/runtime 层，耗时从几分钟到更久，建议只在夜间或手动运行；
- ll-builder 可能在项目目录留下 root-owned 的 overlay 文件，harness 会忽略临时目录清理失败，避免把已通过的构建误判为失败。

## L5：GTK 对话框 / GSettings schema 回归

入口是 [e2e/dialog_test.go](../e2e/dialog_test.go)，默认跳过。

```bash
E2E_DIALOG=1 bash scripts/e2e-dialog.sh
```

脚本用：

```bash
xvfb-run -a dbus-run-session -- go test -tags e2e ./e2e -run TestChooseDirectoryDialog
```

测试通过调试桥调用 `ChooseDirectory`，等 2 秒后确认：

- 应用进程仍然存活；
- `/health` 仍然可访问；
- 请求仍处于挂起状态（原生对话框已打开，等待用户选择）。

这对应“缺少 GTK4 GSettings schema 时打开文件对话框直接 abort”的回归。裸 Xvfb 下可能只出现 1x1 隐藏窗口，所以**不要依赖截图**；如果当前环境让对话框立即返回，测试会 skip 而不是误报通过。

## 环境变量

| 变量 | 用途 |
| --- | --- |
| `E2E_APP_BIN` | L1/L2/L4/L5 使用的 `-tags debug` 二进制 |
| `E2E_SERVER_BIN` | L3 使用的 `-tags server` 二进制 |
| `E2E_URL` | L2 调试桥地址 |
| `E2E_PROJECT_ROOT` | L2 期望的项目根目录 |
| `E2E_FAKE_LOG` | L1/L2 读取的 fake builder 日志 |
| `E2E_SYSTEMD_LOG` | L2 玲珑包模式读取的 fake systemd-run 日志 |
| `E2E_MODE` | L2 当前模式：`host` 或 `linglong` |
| `E2E_ARTIFACTS` | L2 失败截图目录 |
| `CHROME_PATH` | L2 复用的 Chrome 可执行文件 |
| `E2E_UI_MODES` | L2 要跑的模式，默认 `host linglong` |
| `E2E_USE_REAL_DISPLAY` | 设为 `1` 时复用当前 `DISPLAY`，不启动 Xvfb |
| `E2E_SKIP_CONTRACT` | 设为 `1` 时跳过 L1 |
| `E2E_SKIP_UI` | 设为 `1` 时跳过 L2 |
| `E2E_REAL_LL_BUILDER` | 设为 `1` 时启用 L4 |
| `E2E_DIALOG` | 设为 `1` 时启用 L5 |

## CI 建议

```text
PR:      L0 + L1 + L2
Nightly: L3 + L4 + L5
```

- L1/L2 需要 `xvfb`、GTK4/WebKitGTK 运行库；GitHub Actions 的 `ubuntu-latest` 通常自带 Chrome，可直接给 L2 用。
- L1/L2/L3 都覆盖 host + linglong 两种运行路径，CI 不需要真实玲珑容器；真实 systemd/容器行为由 L4 和手工验证覆盖。
- 缓存 `~/.cache/go-build`、`~/go/pkg/mod`、`frontend/node_modules`，以及浏览器缓存，避免每次重装。
- L4 需要真实 `ll-builder` 和网络，建议单独的 nightly job，失败时保留 `ll-builder` 输出。
- L5 必须在隔离的 Xvfb + `dbus-run-session` 中跑；不要在真实 DDE 桌面上弹对话框。

## 已知边界

- L1/L2/L3 的 fake builder / fake systemd-run 只验证调用契约和宿主桥路径，不验证真实玲珑容器；L4 覆盖真实宿主 `ll-builder`，真实包内构建按 [linglong-packaging.md](linglong-packaging.md) 手工验证。
- L2 只覆盖一条主流程，不替代组件级测试；如果 UI 用例继续增长，再考虑拆出更多 `node:test` 文件或引入更完整的 runner。
- 调试桥只监听 `127.0.0.1`，没有认证/TLS，仅用于测试；不要暴露到外部网络。
- `-tags debug` 和 `-tags server` 不要同时使用。
