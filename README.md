# Linglong 工程构建器 · 桌面版 (Wails v3)

基于 [Wails v3](https://v3.wails.io) 的桌面应用，复用纯前端项目的
React + shadcn-ui 界面，并把「构建」「导出」按钮接入本机的
`ll-builder`（如意玲珑构建工具）CLI。

> 已从 Wails v2 升级到 v3，迁移说明见下方「从 v2 升级」一节。

## 功能

- 与纯前端版本相同的 5 步向导（模板 / 基础信息 / 构建环境 / 源码与构建 / 导出）
- 启动时检测本机是否安装 `ll-builder`，在标题栏显示状态徽章
- 步骤 4「构建」：把表单生成的 `linglong.yaml` 写入项目目录，
  并调用 `ll-builder build -f linglong.yaml` 在对应目录执行
- 步骤 5「导出」：设置项目目录、保存 yaml、调用 `ll-builder export` 生成 uab
- 浏览器模式（`npm run dev`）下自动降级：不调用后端，仅演示界面 / 下载 yaml

## Go 后端 API

定义在 `app.go`。v3 采用 **service 模式**：`App` 通过
`application.NewService(NewApp(app))` 注册为服务（见 `main.go`），
前端使用 `wails3 generate bindings` 生成的绑定调用：

| 方法 | 说明 |
| --- | --- |
| `CheckTool() (map)` | 检查 ll-builder 是否可用并返回版本 |
| `SaveProject(dir, content) (string)` | 把 yaml 内容写入目录，返回文件绝对路径 |
| `Build(dir, content, debug bool) (string)` | 保存 yaml 后执行 `ll-builder build`；`debug=true` 时注入调试环境变量 |
| `Export(dir, content, icon string, debug bool) (string)` | 保存 yaml 后执行 `ll-builder export`（可选 `--icon`）；`debug=true` 时注入调试环境变量 |

前端通过 `frontend/src/lib/backend.ts` 封装调用：
- 方法绑定从 `frontend/bindings/linglong-builder-desktop/` 导入（`import { App } from '../../bindings/linglong-builder-desktop'`）
- 后端是否可调用用 `hasWailsBackend()`（检查 `window._wails`）判断；
  区分桌面 / 无头服务端模式用后端 `RuntimeInfo()`（`System.IsDesktop()`
  在服务端模式下不可靠，详见 `backend.ts` 文件头注释）
- 命令实时日志用 `Events.On('cmd:log', ...)`，后端 `app.Event.Emit("cmd:log", logType, line)`
- 非桌面环境（纯浏览器）自动回退为浏览器模式

## 开发

前置条件：Go ≥ 1.25、Node、Wails v3 系统依赖
（GTK4 / webkitgtk-6.0 开发包），以及 [Wails v3 CLI](https://v3.wails.io/getting-started/installation/)
（安装后应能执行 `wails3`）。

```bash
# 依赖 + 前端
cd frontend && npm install && cd ..

# 实时开发（Vite HMR + 后端方法）
wails3 dev

# 纯浏览器开发（无后端调用，仅 UI）
cd frontend && npm run dev
```

## 调试指南

### 1. 纯浏览器调界面（不调用后端）

```bash
cd frontend && npm run dev
```

打开 Vite 打印的地址（默认 `http://127.0.0.1:9245`）。此模式下 `System.IsDesktop()`
为 false，「构建 / 导出」按钮自动降级为浏览器模式（下载 yaml / 提示信息）。

### 2. 在浏览器里调试真实后端调用（推荐）

`wails3 dev` 会先启动 Vite dev server（默认端口 `9245`），再让应用窗口加载它。
v3 的 Vite 插件（`@wailsio/runtime/plugins/vite`）会把 Wails runtime 注入到该页面，
因此**直接用普通浏览器打开 `http://127.0.0.1:9245` 即可真实调用后端和 ll-builder**，
无需 WebKitGTK 窗口：

```bash
wails3 dev
```

打开 `http://127.0.0.1:9245`，页面里 `App.*`（来自 bindings）可用，
点「构建 / 导出」会像桌面窗口一样真实执行（构建产物真实写入项目目录）。
这个页面比 WebKitGTK 窗口更适合自动化测试。

> 端口由 `Taskfile.yml` 的 `VITE_PORT`（默认 9245）决定，也可用
> `wails3 dev -port <port>` 覆盖。

### 3. 用 agent-browser 自动化操作（配合第 2 节）

```bash
# 1) 用可见 Chrome 打开上面的 dev URL（不要 headless），并开 CDP 调试端口
<Chrome 可执行文件> --remote-debugging-port=9223 \
  --user-data-dir=/tmp/chrome-cdp-profile \
  http://127.0.0.1:9245

# 2) agent-browser 连接并操作
agent-browser connect 9223
agent-browser eval 'window.App.CheckTool()'
```

agent-browser 基于 Chrome CDP，可导航、点击、读取日志，适合回归整套 UI 流程。

### 4. 命令行直测后端链路

不经过 UI，直接验证 `ll-builder` 命令与调试环境变量的效果：

```bash
cd ~/linglong-projects
ll-builder build -f linglong.yaml
ll-builder export -f linglong.yaml

# 对比：注入调试环境变量后，输出会出现 DEBUG 级日志
# （waiting child / mapping uid / argv 等）
LINYAPS_BACKTRACE=true LINYAPS_LOG_LEVEL=DEBUG ll-builder export -f linglong.yaml
```

界面里「开启调试模式」开关勾选后，`Build` / `Export` 会向 `ll-builder` 注入上述两个环境变量。

### 5. 日志乱码（ANSI 控制码）处理

`ll-builder` 进度行会输出 `\r` 与 `ESC[2K`（Erase in Line）等控制序列，直接拼接会显示成
`[2K` 乱码。本项目做两层清理：

- Go 端：`app.go` 的 `stripANSI()` 用正则剥离 ANSI 转义并把 `\r` 规范为 `\n`
- 前端：`App.tsx` 的 `sanitizeAnsi()` 再兜底一遍

注意两个函数都要**先处理 `\r\n` → `\n`，再处理单独的 `\r` → `\n`**，否则会出现双换行。

### 6. 改 Go 绑定后的注意事项

- 修改 `app.go` 的绑定方法签名后，运行 `wails3 generate bindings -ts` 重新生成
  `frontend/bindings/` 的类型绑定（含事件类型支持）
- **必须带 `-ts`**：wails v3.0.0-beta.15 的生成器默认输出 `.js`（JSDoc 类型注解），
  只有 `-ts` 才会生成与项目一致的 `.ts`（`frontend/bindings/*.ts`）。漏掉 `-ts` 时
  生成器的 `-clean` 会先删掉现有 `.ts` 再写 `.js`，造成大范围 diff。
- WebKitGTK 窗口对 HMR 的可靠性有限：改动 Go / 前端后，建议重启 `wails3 dev`，
  或直接刷新第 2 节的浏览器页面

## 构建发布

```bash
wails3 build
# 产物：bin/linglong-builder
```

> 说明：`wails3 build` 会先构建前端再嵌入二进制，随后生成桌面图标等资源。
> 每次改动 `app.go` 的绑定方法后，重新运行 `wails3 build`
> （或 `wails3 generate bindings`）以同步前端绑定。

其他常用命令：`wails3 task package`（生成 deb/rpm/AppImage 等安装包）、
`wails3 task run`（运行已构建产物）。

## 从 v2 升级

本项目已从 Wails v2 升级到 v3，主要变更（对应官方 [v2 → v3 迁移手册](https://v3.wails.io/migration/v2-to-v3/)）：

| 主题 | v2 | v3 |
| --- | --- | --- |
| 应用入口 | `wails.Run(&options.App{...})` | `application.New(application.Options{...})` + `app.Window.NewWithOptions(...)` + `app.Run()` |
| 绑定对象 | `Bind: []interface{}{app}` | `application.NewService(&App{...})`（service 模式） |
| 事件 | `runtime.EventsEmit(ctx, "cmd:log", ...)` | `app.Event.Emit("cmd:log", ...)` |
| 目录选择 | `runtime.OpenDirectoryDialog(ctx, ...)` | `app.Dialog.OpenFile().CanChooseDirectories(true).PromptForSingleSelection()` |
| 前端绑定 | `window.go.main.App.*`（`frontend/wailsjs`） | `import { App } from '../bindings/linglong-builder-desktop'`（`wails3 generate bindings -ts`） |
| 前端 runtime | `window.runtime` | `@wailsio/runtime`（`Events.On` / `System.IsDesktop`） |
| 项目配置 | `wails.json` | `Taskfile.yml` + `build/config.yml` |
| 命令 | `wails dev` / `wails build` | `wails3 dev` / `wails3 build` |
| 系统依赖 | webkit2gtk / gtk3 | GTK4 / webkitgtk-6.0 |

## 目录结构

```
├── main.go / app.go        # Wails v3 入口与 ll-builder 后端服务
├── Taskfile.yml            # v3 项目配置（APP_NAME / BIN_DIR / VITE_PORT）
├── build/                  # v3 构建配置（config.yml）与各平台打包资源
├── templates/              # 项目模板（dtk6-cmake 等，嵌入二进制）
└── frontend/               # React + Vite + shadcn-ui 前端
    ├── bindings/           # wails3 generate bindings 生成的前端绑定
    └── src/lib/backend.ts  # 前端 <-> 后端桥接（含浏览器降级）
```
