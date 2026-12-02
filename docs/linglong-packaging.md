# 把 Linglong 工程构建器打包成玲珑应用（方案）

> 目标：把本仓库的 Wails v3 桌面应用本身打成玲珑包（Linyaps），
> 安装后从启动器打开、界面可用，并且「构建 / 导出 / 试运行」仍然调用
> **宿主真实的 ll-builder**。

## 1. 结论

1. **不要把 ll-builder 塞进容器里跑**。玲珑应用容器里没有 `ll-builder`，
   也看不到 `/var/lib/linglong`；把宿主二进制 bind 进来会缺库，把
   ll-builder 复制进来则要自己维护 base 层、helper、嵌套 overlay，成本高且随
   linyaps 升级易碎（第 2 节有实测）。容器内嵌套 overlay 也不可用。
2. **推荐架构：玲珑包只装 UI，构建动作通过 `systemd-run --user` 丢给宿主
   执行**。容器里的 session bus 是宿主的，`systemd-run --user --pipe --wait`
   可以让命令在宿主 user manager 上跑，stdin/stdout/stderr 通过 D-Bus 传回，
   退出码也能传回。已实测（第 6 节）。
3. **备选：宿主侧 agent**。如果以后 linyaps 收紧 session bus（不再挂
   `/run/user/<uid>/bus` 或加 D-Bus 过滤），退回到「宿主常驻小服务 +
   `$HOME` 下 unix socket」的方案，应用侧接口不变（第 7 节）。
4. WebKitGTK 在非 `/usr` 前缀下需要按 `cn.linyaps.tauri.demo` 的办法处理
   helper 路径；WebKit 自带的 bwrap 沙箱在玲珑容器内起不来，先关闭
   （第 5 节）。外层玲珑沙箱不受影响。

## 2. 实测约束（UOS 25 / linyaps 1.14.3 / base 25.2.1）

| 项 | 实测结果 | 影响 |
| --- | --- | --- |
| 容器内 `ll-builder` | `command -v ll-builder` 为空 | 不能直接调用 |
| 容器内 `/var/lib/linglong` | 不存在 | 即使复制 ll-builder 也没有 base 层/仓库 |
| `/run/host/rootfs` | 存在，只读挂载的宿主根 | 宿主 `ll-builder` 可执行文件可见，但 |
| 宿主编译的 ll-builder 在容器内运行 | 缺 `libostree-1.so.1`；带宿主 `LD_LIBRARY_PATH` 时 stack smashing | 宿主二进制与 base 库 ABI 不兼容 |
| 嵌套 user namespace | `unshare -Urm` 可用 | 不是绝对障碍 |
| 嵌套 overlayfs | `lowerdir` 在容器只读 overlay 上失败；`lowerdir` 在 `$HOME`（真实文件系统）上成功 | 想在容器里跑 ll-builder 必须把 `LINGLONG_ROOT` 放 `$HOME`，重复下载 base |
| base 25.2 内容 | 只有 gtk3，无 gtk4 / webkitgtk-6.0；无 gcc/go/node | 运行库必须自带 |
| `buildext.apt.depends` | 能把 `libgtk-4-1`、`libwebkitgtk-6.0-4` 及依赖闭包装进 `$PREFIX/lib` | 不用手写 deb 清单 |
| 包体积 | 含 gtk4+webkit 的 UAB 实测 **171 MB**（`..._0.1.0.0_x86_64_main.uab`） | 可接受，注意商店大小限制 |
| `systemd-run --user` | 容器内可用，命令在**宿主**执行 | 宿主桥可行（第 6 节） |
| 整包构建 | `ll-builder build` 成功（Go 1.25 + Node 24 + gtk4/webkit6-dev） | 配方可用 |
| 整包运行 | `ll-builder run` 出窗口，WebKit helper 正常派生，前端渲染 | UI 包验证通过 |
| 宿主桥（整包内） | 标题栏显示「ll-builder 1.14.3」，`LINGLONG_APPID` 检测生效 | 端到端验证通过 |
| 宿主桥可见性 | 在宿主 unit 里能看到 `/var/lib/linglong`、`/usr/bin/ll-builder`、宿主 `$HOME`、`DISPLAY=:0` | 构建/试运行都能跑 |
| 退出码 | `systemd-run --wait --pipe` 返回 unit 的退出码（`exit 7` → `7`） | 现有错误处理可复用 |
| 停止 unit | `systemd-run --user --pipe --collect systemctl --user stop <unit>` 可用 | 支持「结束试运行」 |

## 3. 总体架构

```
┌────────────────────────────── 玲珑容器（ll-box） ──────────────────────────────┐
│  Wails UI（本仓库）                                                            │
│    · 表单 / AI / 日志展示                                                      │
│    · Runner 抽象：本地直接 exec  |  沙箱内经 systemd-run 转发                   │
│    · 首次运行把 host-run.sh 释放到 $HOME/.local/share/...                      │
└───────────────────────────────┬───────────────────────────────────────────────┘
                                │ $HOME 共享 + session bus（/run/user/<uid>/bus）
┌───────────────────────────────▼───────────────────────────────────────────────┐
│  宿主 systemd --user                                                          │
│    └─ transient unit: /bin/sh host-run.sh build <dir> <yaml> <debug>           │
│         └─ ll-builder build -f linglong.yaml                                  │
│              └─ /var/lib/linglong、ll-box、base/runtime 层（宿主的真实环境）     │
└───────────────────────────────────────────────────────────────────────────────┘
```

关键点：

- **容器与宿主共享 `$HOME`**（实测容器里看到的就是宿主家目录），所以项目目录、
  `~/.config`、`~/.cache` 都是同一份；AI 的文件工具不需要改。
- **不需要额外守护进程**：`systemd-run` 就是桥；unit 结束即清理
  （`--collect`）。
- 构建产物仍然落在宿主 `$HOME` 下的项目和 `/var/lib/linglong`，与手动跑
  `ll-builder` 完全一致。

## 4. 玲珑包定义

已经放在仓库根目录：[linglong.yaml](../linglong.yaml)。

```yaml
version: "1"
package:
  id: cn.org.linyaps.builder.desktop   # 发布前换成自己的命名空间
  name: linglong-builder-desktop
  version: 0.1.0.0
  kind: app
command: [start-linglong-builder-desktop]
base: org.deepin.base/25.2.1

buildext:
  apt:
    depends: [libgtk-4-1, libwebkitgtk-6.0-4]
```

- `base` 用 25.2（Deepin 25 / glibc 2.38），与宿主 UOS 25 的 ABI 接近；
  三位的 base 版本号支持模糊匹配。
- `buildext.apt.depends` 负责把 GTK4/WebKit 及闭包装进
  `$PREFIX/lib/x86_64-linux-gnu`，玲珑运行时会把这些库加进搜索路径；
  探针验证 `ldd` 无缺失、应用能启动。
- `command` 指向启动包装脚本，真正的二进制叫
  `linglong-builder-desktop-bin`，避免和包装脚本重名。
- 桌面文件/图标装到 `$PREFIX/share/applications`、`$PREFIX/share/icons`，
  `ll-cli install` 时会生成 `entries/` 里的 `Exec=ll-cli run <id> -- ...`。

构建脚本要点（完整见 yaml）：

1. `apt-get install` 构建期依赖（gtk4/webkit6 开发包、xz）；
2. 通过 `sources`（`kind: file` + 官方 `digest`）取 Go 1.25 与 Node 24：
   `ll-builder` 会把文件缓存到 `LINGLONG_FETCH_CACHE`（本机是
   `/mnt/data/linglong/cache`），并物化到项目的 `linglong/sources/`；
   构建脚本直接 `tar` 这两个文件，不再每次 `curl`；
3. `GOPROXY=https://goproxy.cn,direct`（容器里 `proxy.golang.org` 不可达）；
4. 先 `npm ci && npm run build`（`//go:embed all:frontend/dist` 需要）；
5. `CGO_ENABLED=1 go build -tags production`（不需要 wails3 CLI，绑定已提交）；
6. 生成启动脚本（替换 `@APP_FILES@`、`@WK_TMP@`），装桌面文件/图标/宿主脚本。

> 首次 `ll-builder build` 会下载 Go/Node/npm 依赖，几分钟；之后 source
> 命中 `LINGLONG_FETCH_CACHE`，删掉项目 `linglong/` 也不会重新下载。

构建期踩过的坑（已写进 yaml）：

- 构建容器里 **没有 `HOME`**，Go 会报 `module cache not found`，需要显式设置
  `GOPATH` / `GOMODCACHE` / `GOCACHE`。
- 桌面文件名必须以 `package.id` 开头（`config-check.sh` 会校验），所以是
  `cn.org.linyaps.builder.desktop.desktop`。
- 容器里 `proxy.golang.org` 不可达，用 `goproxy.cn`；npm 官方源可用。
- `go.dev` / `nodejs.org` 偶发卡死（本次构建遇到下载停在 916KB），yaml 的
  `sources` 固定用阿里云 Go 镜像 + npmmirror Node 镜像，并用官方 sha256
  作为 `digest` 校验；不再在构建脚本里写多 URL fallback。
- base 25.2 只有 gtk3 的 GSettings schema，没有 gtk4 的
  `org.gtk.gtk4.Settings.FileChooser`。Wails 的 `GtkFileDialog` 构造时会
  `g_settings_new` 这个 schema，缺失时 GLib 直接
  `GLib-GIO-ERROR ... Settings schema ... is not installed` 并 abort，
  表现为点「更改保存位置 / 打开现有项目」时整个应用闪退。构建脚本把
  `/usr/share/glib-2.0/schemas/org.gtk.gtk4.*.gschema.xml` 装进
  `$PREFIX/share/glib-2.0/schemas` 并 `glib-compile-schemas`；运行时
  `$PREFIX/share` 在 `XDG_DATA_DIRS` 里，glib 能直接读到。

## 5. WebKitGTK 适配（参考 cn.linyaps.tauri.demo）

WebKitGTK 把 helper 进程目录编译死在
`/usr/lib/x86_64-linux-gnu/webkitgtk-6.0`，而玲珑应用在
`/opt/apps/<id>/files` 下，且容器 `/usr` 只读，无法补软链。

采用 tauri demo 的等长替换 + `/tmp` 软链方案
（[start.sh.in](../packaging/linglong/start.sh.in)）：

```sh
orig=/usr/lib/x86_64-linux-gnu/webkitgtk-6.0
tmpdir=$(mktemp -d "/tmp/wk$(printf 'X%.0s' $(seq 1 $((${#orig}-7))))")
sed -i -b "s|$orig|$tmpdir|g" libwebkitgtk-6.0.so.4   # 等长，不能改长度
ln -sfn "$PREFIX/lib/x86_64-linux-gnu/webkitgtk-6.0" "$tmpdir"
```

两个实现细节（已踩过）：

1. **替换时机**：`buildext.apt.depends` 的库是在 *build 之后* 才装进
   `$PREFIX` 的，构建脚本里改不到。所以启动脚本在**首次启动**时把
   `libwebkitgtk-6.0.so.4.*` 复制到
   `${XDG_CACHE_HOME:-$HOME/.cache}/linglong-builder-desktop/webkit/<版本>/` 再 `sed`，
   只把该缓存目录放进 `LD_LIBRARY_PATH`。缓存按真实 soname 分目录，并记录
   生成时的 `$T`；应用/WebKit 升级导致 `$T` 变化时自动重建，避免软链失效。
2. **不要把整个 `$PREFIX/lib` 放进 `LD_LIBRARY_PATH`**：里面可能有 libc 等
   系统库，和 base 冲突会直接段错误；其余库交给玲珑的 rpath。

WebKit 的 bwrap 进程沙箱在玲珑容器里起不来（嵌套 namespace + dbus proxy），
启动脚本设置：

```sh
export WEBKIT_DISABLE_SANDBOX_THIS_IS_DANGEROUS=1
```

- 风险：WebKit 的渲染/网络进程不再隔离。
- 缓解：本应用只加载内嵌的前端资源，不提供任意网址浏览；外层仍有玲珑沙箱。
- 后续：若要在 UI 里渲染外部网页，需要把 bwrap 沙箱找回来（单独 issue）。

## 6. 宿主桥：systemd-run（推荐）

### 6.1 调用形式

容器内应用执行：

```sh
systemd-run --user --wait --pipe --collect \
  --unit=llbuilder-build-<唯一后缀> \
  /bin/sh "$HOME/.local/share/linglong-builder-desktop/host-run.sh" \
  build /home/u/proj linglong.yaml 0
```

- `--user`：宿主 user manager（容器里的 `/run/user/<uid>/bus` 就是宿主总线）；
- `--wait`：阻塞到 unit 结束，**退出码透传**（实测）；
- `--pipe`：unit 的 stdout/stderr 通过 D-Bus fd 传回，可实时流式；
- `--collect`：unit 结束后清理；
- `--unit`：固定名字，便于「结束试运行」时 `systemctl --user stop`。

### 6.1.1 环境变量（重要）

`systemd-run` 起的 transient unit **不继承调用方的环境**，只继承 systemd
user manager 启动时的环境。容器里的 `DISPLAY=:0`、`XAUTHORITY=
/run/linglong/Xauthority` 不会自动带过去；实测宿主 manager 没有 `DISPLAY`
时，`ll-builder run` 里的 Qt 应用直接报
`qt.qpa.xcb: could not connect to display`，退出码 139（35584/256）。

所以 `builderCommand` 对下面这些变量显式加 `--setenv=KEY=VALUE`：

- GUI：`DISPLAY`、`WAYLAND_DISPLAY`、`XDG_SESSION_TYPE`、
  `XDG_CURRENT_DESKTOP`、`QT_QPA_PLATFORM`、`GDK_BACKEND`、`PULSE_SERVER`
- 语言：`LANG`、`LC_ALL`、`LC_CTYPE`、`LC_MESSAGES`
- 代理：`http_proxy` / `https_proxy` / `no_proxy`（含大写）

不转发 `XAUTHORITY`：容器里的值是 `/run/linglong/Xauthority`，宿主上不存在；
`host-run.sh` 会改用宿主 `$HOME/.Xauthority`（`ll-builder` 启动容器时自己
还会再注入容器内的 XAUTHORITY）。`XDG_RUNTIME_DIR` / `DBUS_SESSION_BUS_ADDRESS`
通常由 user manager 提供，缺失时 `host-run.sh` 按宿主 uid 补上。

无 GUI 也能验证 env 是否真的到了容器：用一个只打印环境的测试应用走
`systemd-run` 跑一遍，输出里能看到 `DISPLAY=:7`，说明链路生效。

`host-run.sh` 是一个**白名单执行器**（[host-run.sh](../packaging/linglong/host-run.sh)）：

```sh
host-run.sh check
host-run.sh open   <dir> [file:// URI]
host-run.sh build  <dir> <yaml> <debug>
host-run.sh export <dir> <yaml> <debug> [-- 额外参数]
host-run.sh run    <dir> <yaml> <debug>
host-run.sh stop   <unit>
```

- 只接受上述动作，不接受任意命令字符串；
- 项目目录必须位于 `$HOME` 下；
- `open` 带 URI 时通过 `dbus-send` 调用 FileManager1.ShowItems 让文件管理器
  选中该文件，失败时退化为只打开目录；
- `debug=1` 时注入 `LINYAPS_BACKTRACE` / `LINYAPS_LOG_LEVEL`；
- `stop` 只接受 `llbuilder-*` 前缀的 unit；
- 项目目录必须在 `$HOME` 下（宿主 unit 以当前用户身份运行，避免被 AI/表单
  诱导去构建系统目录）；不满足时返回明确错误，界面提示换目录。

### 6.2 应用侧改动（Go，已实现）

> 代码在 `hostbridge.go`（新增）、`app.go`、`ai.go`；单元测试在
> `hostbridge_test.go`。

1. 新增 `builderCommand` 抽象（`hostbridge.go`）：

   ```go
   type runner interface {
       // 返回要执行的程序、参数；dir 为空表示由 host-run.sh 自己 cd
       command(kind, dir string, debug bool, args ...string) (name string, argv []string)
   }
   ```

   - 普通桌面：`name="ll-builder"`，`argv=args`，`cmd.Dir=dir`（现状）；
   - 玲珑内：`name="systemd-run"`，`argv` 为 6.1 的形式，`cmd.Dir=""`。

2. 沙箱检测：**只看 `LINGLONG_APPID` 环境变量**（ll-cli/ll-builder 会为每个
   应用进程注入；实测容器内为 `cn.org.linyaps.builder.desktop`，宿主为空）：

   ```go
   func inLinglong() bool { return os.Getenv("LINGLONG_APPID") != "" }
   ```

   有该变量就认为在玲珑里，构建命令一律走 `systemd-run`；不使用
   `/run/host/rootfs`、`XAUTHORITY` 之类的路径猜测。`systemd-run` 不存在或
   宿主桥不可用时，错误会直接显示在界面/日志里。

3. `CheckTool()` 走同一个 runner（host 模式执行 `host-run.sh check`），
   解析 `ll-builder` 版本，标题栏状态点逻辑不变。

4. `runCommandStream` / `startCommandStream`：只把 `name/args` 换成 runner
   生成的即可；`cmd:log` 事件、AI 的 `ai:tool` 事件都不用改。

5. `StopRun()`：host 模式下执行
   `systemd-run --user --pipe --collect /bin/sh host-run.sh stop <unit>`；
   local 模式保持现有的 `/proc` 扫描 + `kill`。

6. `host-run.sh` 通过 `//go:embed` 打进二进制，首次运行释放到
   `${XDG_DATA_HOME:-$HOME/.local/share}/linglong-builder-desktop/host-run.sh`
   （0755，仅当 `XDG_DATA_HOME` 位于 `$HOME` 下才采用，否则回退），内容变化
   时覆盖；包内 `$PREFIX/share/linglong-builder-desktop/host-run.sh` 也装了一份
   备用。

7. 日志过滤：`systemd-run --pipe` 会输出
   `Running as unit: ...`、`Finished with result: ...`、`Service runtime: ...`
   等行，写进 `cmd:log` 前过滤掉。

### 6.3 为什么可行 / 边界

- 实测宿主 unit 里 `id -un` 是当前用户，能看到 `/var/lib/linglong` 和
  `/usr/bin/ll-builder`，`DISPLAY=:0` 也可用 → 试运行窗口会出现在宿主桌面。
- 这是**有意的沙箱出口**：能读 session bus 的进程都可以用 `systemd-run`
  以当前用户身份在宿主执行命令。只适合自用/开发者工具；如果要上架，
  需要安全评审，或改用第 7 节的白名单 agent。
- 依赖 linyaps 当前「把宿主 session bus 挂进容器」的实现。若未来收紧，
  启动探测会失败，按第 7 节降级；不要假设它永远可用。

### 6.4 自动化测试（浏览器）

Wails 支持 `-tags server` 的无头 HTTP 模式，前端通过 WebSocket 调后端，
可以用浏览器自动化工具（如 agent-browser）直接驱动，不需要点 GTK 窗口：

```bash
go build -tags server -o /tmp/lbd-server .
LINGLONG_APPID=cn.org.linyaps.builder.desktop \
  WAILS_SERVER_PORT=18080 /tmp/lbd-server
# 浏览器打开 http://127.0.0.1:18080
```

实测：新建空模板项目 → 下一步 → 点「构建」，日志实时返回，最后
`Successfully build org.example.demo / Build completed successfully.`。
`LINGLONG_APPID` 置位后走的就是宿主 `systemd-run` 链路，和玲珑包内一致。

![server 模式下的构建成功日志](assets/server-mode-build-success.png)

> GTK/WebKit 窗口本身没有 CDP 接口，agent-browser 不能直接附加上去；
> 上面的 server 模式是 Wails 官方提供的可测试面。真实容器内的
> `CheckTool` 已单独验证（见 6.3 截图）。

## 7. 备选：宿主 agent（bus 被收紧时）

- 一个静态链接的 `ll-builder-agent`，systemd user service 常驻；
- unix socket 放 `${XDG_CACHE_HOME:-$HOME/.cache}/linglong-builder-desktop/agent.sock`
  （`$HOME` 与容器共享；`/run/user` 不共享）；
- 协议：换行分隔 JSON，方法 `check/build/export/run/stop`，事件
  `log/exit`；与 6.1 的 `host-run.sh` 动作一一对应；
- 安装：应用首次运行把二进制和 unit 文件写到 `$HOME/.local/...`、
  `~/.config/systemd/user/`，引导用户执行一次
  `systemctl --user enable --now ll-builder-agent`（或写 autostart）。

代价：多一个守护进程和安装步骤；好处：不依赖 session bus、可精确控制
socket 权限。**当前不需要**，作为降级路径保留。

## 8. 构建与发布

```bash
# 开发机（已装 linglong-builder / ll-builder）
git clone <repo> && cd linglong-builder-desktop
ll-builder build  -f linglong.yaml          # 产出 develop/binary 模块
ll-builder run    -f linglong.yaml          # 在容器里启动，验证 UI
ll-builder export -f linglong.yaml          # 产出 .uab（实测 171 MB）

# 安装验证
ll-cli install ./cn.org.linyaps.builder.desktop_0.1.0.0_x86_64_main.uab
ll-cli run cn.org.linyaps.builder.desktop
```

CI（建议）：

1. 在装有 `ll-builder` 的 runner 上跑 `ll-builder build`；
2. 跑 `ll-builder run -- /bin/true` 做冒烟（GUI 在 CI 里可用 xvfb 或跳过）；
3. `ll-builder export` 上传 artifact；
4. 发布走仓库（`ll-builder push`）或直接分发 UAB。

## 9. 分阶段计划

| 阶段 | 内容 | 验收 |
| --- | --- | --- |
| P0（1–2 天） | 仓库根 `linglong.yaml`、启动脚本、桌面/图标；容器内能起 UI | `ll-builder run` 出窗口，前端资源加载，AI 设置页可打开 |
| P1（1–2 天） | `builderCommand` + systemd-run 宿主桥 + `host-run.sh`（已实现，单测通过）；CheckTool/Build/Export/Run/Stop | 容器内点「构建」能出日志并成功；「结束试运行」有效；非沙箱直接运行不回归 |
| P2（1 天） | 错误提示（桥不可用/未装 ll-builder）、日志过滤、首次释放脚本、打包文档 | 新用户按文档一次跑通 |
| P3（可选） | WebKit 沙箱恢复、agent 降级路径、商店元数据/截图 | 安全评审通过 |

## 10. 验收清单

- [ ] `ll-builder build` 成功，包内 `ldd` 无缺失
- [ ] `ll-builder run` 窗口正常，中文显示正常（宿主字体挂载）
- [ ] 新建/打开项目，`linglong.yaml` 能写入 `$HOME` 下项目目录
- [ ] 点「更改保存位置」「打开现有项目」能弹出系统文件选择框，应用不闪退
- [ ] 标题栏显示宿主 `ll-builder` 版本（经宿主桥）
- [ ] 构建日志实时滚动（`cmd:log`）
- [ ] 导出生成 `.uab`
- [ ] 试运行启动，`StopRun` 能结束 unit 和 ll-box
- [ ] AI 助手能调用 build/export 工具（走同一 runner）
- [ ] 非沙箱桌面构建（`go build` 直接跑）行为不变

## 11. 风险与对策

| 风险 | 影响 | 对策 |
| --- | --- | --- |
| session bus 被 linyaps 收紧 | 宿主桥失效 | 启动探测 + 降级 agent；关注 linyaps release notes |
| systemd 用户实例未运行 | `systemd-run` 失败 | 界面提示；文档要求 systemd 会话 |
| WebKit 沙箱关闭 | 渲染进程无隔离 | 只加载本地资源；后续单独解决 bwrap |
| 包体积 ~170MB | 下载/商店限制 | 可评估 runtime 方案（自建 webkit runtime 层） |
| 运行时依赖 base 25.2 | 老系统不兼容 | 明确支持 UOS 25 / Deepin 25 |
| `buildext` 在库安装后无法构建期改写 | 首次启动多一次 89MB 拷贝 | 可改用 tauri demo 的 vendored deb 方案，在 build 阶段装库并改写 |
| 包 ID 命名 | 发布冲突 | 发布前改成自己的反向域名 |

## 12. 附录：实测记录（2026-12-01）

```text
# 容器内
$ ll-cli run org.deepin.base -- sh -c 'command -v ll-builder; ls /var/lib/linglong'
（无输出）

# 宿主桥
$ systemd-run --user --wait --pipe --collect /bin/sh -c 'id -un; ls -d /var/lib/linglong; command -v ll-builder'
ut000069
/var/lib/linglong
/usr/bin/ll-builder
Finished with result: success

# 退出码透传
$ systemd-run --user --wait --pipe /bin/sh -c 'exit 7'; echo $?
7

# 真实构建（从容器内发起，宿主执行）
$ systemd-run --user --wait --pipe --collect --working-directory=$HOME/llprobe \
    /bin/sh -c 'll-builder build -f linglong.yaml'
Successfully build cn.org.linyaps.probe
Build completed successfully.

# 用最终包里的 host-run.sh 走宿主桥
$ systemd-run --user --wait --pipe --collect \
    /bin/sh "$HOME/.local/share/linglong-builder-desktop/host-run.sh" check
如意玲珑构建工具版本1.14.3
```

整包验证（`/tmp/pkgtest` 临时克隆）：

```text
$ ll-builder build -f linglong.yaml
Successfully build cn.org.linyaps.builder.desktop
Build completed successfully.

$ ll-builder run -f linglong.yaml
（窗口标题「Linglong 工程构建器」，1200x860，前端正常渲染；
  容器内状态显示「ll-builder 未找到」，由宿主桥补上）

$ ll-builder export -f linglong.yaml
cn.org.linyaps.builder.desktop_0.1.0.0_x86_64_main.uab   171M
```

接入宿主桥后，容器内的标题栏状态从「ll-builder 未找到」变为宿主的
「ll-builder 1.14.3」（绿点），说明 `LINGLONG_APPID` 检测 + `systemd-run`
调用链在真实包里生效：

![玲珑包内通过宿主桥识别 ll-builder](assets/linglong-builder-host-bridge.png)

环境变量（容器内）：

```text
$ echo $LINGLONG_APPID
cn.org.linyaps.builder.desktop
```

WebKit 探针（容器内运行本应用二进制）：

```text
INF Platform Info: ... GTK=4.18.6 WebKitGTK=2.52.5
INF [AssetFileServerFS] Handling request url=/ ...
（helper 路径改写 + 关闭 WebKit 沙箱后 UI 资源正常加载）
```
