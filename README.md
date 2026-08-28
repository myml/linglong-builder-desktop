# Linglong 工程构建器 · 桌面版 (Wails)

基于 [Wails v2](https://wails.io) 的桌面应用，复用纯前端项目的
React + shadcn-ui 界面，并把「构建」「导出」按钮接入本机的
`ll-builder`（如意玲珑构建工具）CLI。

## 功能

- 与纯前端版本相同的 5 步向导（模板 / 基础信息 / 构建环境 / 源码与构建 / 导出）
- 启动时检测本机是否安装 `ll-builder`，在标题栏显示状态徽章
- 步骤 4「构建」：把表单生成的 `linglong.yaml` 写入项目目录，
  并调用 `ll-builder build -f linglong.yaml` 在对应目录执行
- 步骤 5「导出」：设置项目目录、保存 yaml、调用 `ll-builder export` 生成 uab
- 浏览器模式（`npm run dev`）下自动降级：不调用后端，仅演示界面 / 下载 yaml

## Go 后端 API

定义在 `app.go`，绑定到前端 `window.go.main.App`：

| 方法 | 说明 |
| --- | --- |
| `CheckTool() (map)` | 检查 ll-builder 是否可用并返回版本 |
| `SaveProject(dir, content) (string)` | 把 yaml 内容写入目录，返回文件绝对路径 |
| `Build(dir, content, debug bool) (string)` | 保存 yaml 后执行 `ll-builder build`；`debug=true` 时注入调试环境变量 |
| `Export(dir, content, icon string, debug bool) (string)` | 保存 yaml 后执行 `ll-builder export`（可选 `--icon`）；`debug=true` 时注入调试环境变量 |

前端通过 `frontend/src/lib/backend.ts` 封装调用，`window.go` 不存在时
自动回退为浏览器模式。

## 开发

前置条件：Go ≥ 1.21、Node、以及 Wails 所需的系统依赖
（webkit2gtk / gtk3 开发包）。

```bash
# 依赖 + 前端
cd frontend && npm install && cd ..

# 实时开发（Vite HMR + 后端方法）
wails dev

# 纯浏览器开发（无后端调用，仅 UI）
cd frontend && npm run dev
```

## 调试指南

### 1. 纯浏览器调界面（不调用后端）

```bash
cd frontend && npm run dev
```

打开 Vite 打印的地址（默认 `http://localhost:5173`）。此模式下 `window.go` 不存在，
「构建 / 导出」按钮自动禁用，仅用于调整 UI 样式与交互。

### 2. 在浏览器里调试真实后端调用（推荐）

`wails dev` 会额外启动一个「浏览器开发服务器」，把 Go 方法注入到普通浏览器页面，
所以可以**不用 WebKitGTK 窗口、直接在 Chrome 里真实调用后端和 ll-builder**：

```bash
wails dev
```

启动后终端会打印一行（端口每次可能不同）：

```
To develop in the browser and call your bound Go methods from Javascript, navigate to: http://localhost:34115
```

打开该地址，页面里 `window.go.main.App.*` 可用，点「构建 / 导出」会像桌面窗口一样真实执行
（构建产物真实写入项目目录）。这个页面比 WebKitGTK 窗口更适合自动化测试。

### 3. 用 agent-browser 自动化操作（配合第 2 节）

```bash
# 1) 用可见 Chrome 打开上面的 browser dev URL（不要 headless），并开 CDP 调试端口
<Chrome 可执行文件> --remote-debugging-port=9223 \
  --user-data-dir=/tmp/chrome-cdp-profile \
  http://localhost:34115

# 2) agent-browser 连接并操作
agent-browser connect 9223
agent-browser eval 'window.go.main.App.CheckTool()'
```

agent-browser 基于 Chrome CDP，可导航、点击、读取日志，适合回归整套 UI 流程。

### 4. 连接 WebKitGTK 桌面窗口（仅可尝试）

```bash
WEBKIT_INSPECTOR_SERVER=127.0.0.1:9222 wails dev
```

会开启 WebKit 调试端口。注意：WebKitGTK 的 inspector 协议与 Chrome CDP **不完全兼容**
（`/json/version`、`/json/list` 均不可用），agent-browser 无法直接连接。
需要自动化时请用第 2、3 节的浏览器方案。

### 5. 命令行直测后端链路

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

### 6. 日志乱码（ANSI 控制码）处理

`ll-builder` 进度行会输出 `\r` 与 `ESC[2K`（Erase in Line）等控制序列，直接拼接会显示成
`[2K` 乱码。本项目做两层清理：

- Go 端：`app.go` 的 `stripANSI()` 用正则剥离 ANSI 转义并把 `\r` 规范为 `\n`
- 前端：`App.tsx` 的 `sanitizeAnsi()` 再兜底一遍

注意两个函数都要**先处理 `\r\n` → `\n`，再处理单独的 `\r` → `\n`**，否则会出现双换行。

### 7. 改 Go 绑定后的注意事项

- 修改 `app.go` 的绑定方法签名后，运行 `wails generate module`（或 `wails build`）
  重新生成 `frontend/wailsjs` 的 TypeScript 绑定
- WebKitGTK 窗口对 HMR 的可靠性有限：改动 Go / 前端后，建议重启 `wails dev`，
  或直接刷新第 2 节的浏览器页面

## 构建发布

```bash
wails build
# 产物：build/bin/linglong-builder
```

> 说明：`wails build` 会先构建前端再嵌入二进制。每次改动 `app.go`
> 的绑定方法后，重新运行 `wails build`（或 `wails generate module`）
> 会自动重新生成 `frontend/wailsjs` 的 TypeScript 绑定。

## 目录结构

```
├── main.go / app.go        # Wails 入口与 ll-builder 后端绑定
├── wails.json              # Wails 项目配置
├── build/                  # 构建产物与打包资源
└── frontend/               # React + Vite + shadcn-ui 前端（含 wailsjs 绑定）
    └── src/lib/backend.ts  # 前端 <-> 后端桥接（含浏览器降级）
```
