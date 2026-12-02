# 浏览器调试桥（`-tags debug`）

桌面版（Wails + GTK）的后端绑定只存在于 WebView 内部：前端通过 `wails://` scheme 和
native bridge 调 Go，进程不监听任何 TCP 端口，普通浏览器无法连接。`server` 模式虽然
提供 HTTP + WebSocket，但它是另一套编译产物，没有 GTK 文件对话框。

`-tags debug` 在桌面进程里额外启动一个**仅本机可访问**的 HTTP 端点，把同一套绑定暴露
给浏览器：页面、调用、事件都走真实后端，GTK 对话框也仍然是桌面进程弹的。它只用于
测试/调试，生产构建（`-tags production`）不会包含这段代码。

实现上，调试桥复用了 Wails 的 `application.HTTPTransport`（负责 `/wails/runtime` 的
JSON 解析、chunked body、错误格式和响应编码）和 `application.MessageProcessor`（负责
把 `{object, method, args}` 派发到绑定方法）；没有复用 `server` 模式的 `serverApp`——
它和 GTK 桌面是互斥的两套 `platformApp` 实现，无法同时编译进一个二进制。

## 构建与启动

```bash
cd frontend && npm run build
cd ..
go build -tags debug -o /tmp/linglong-builder-debug .
DISPLAY=:0 /tmp/linglong-builder-debug
```

启动日志里会出现：

```text
[debug-bridge] 浏览器调试端已启动：http://127.0.0.1:9246/ （仅监听 127.0.0.1，-tags debug 专用）
```

浏览器打开 `http://127.0.0.1:9246/` 即可。页面加载的是内嵌的 `frontend/dist`，点击按钮
会通过 `POST /wails/runtime` 调用真实的 Go 方法（`application.MessageProcessor` 派发），
和桌面窗口里的行为一致。

| 环境变量 | 作用 | 默认 |
| --- | --- | --- |
| `LLBUILDER_DEBUG_BRIDGE_PORT` | HTTP 监听端口 | `9246` |
| `LLBUILDER_DEBUG_BRIDGE=0` | 禁用调试桥（桌面窗口照常启动） | 不设置即启用 |

端口被占用时只打日志、不阻止桌面窗口启动。

## 它暴露了什么

| 路径 | 用途 |
| --- | --- |
| `GET /` | 前端静态资源（SPA 路由回退到 `index.html`） |
| `POST /wails/runtime` | Wails 运行时调用入口：`{object, method, args}`，与 WebView 内一致 |
| `GET /wails/events` | SSE 事件流；`/wails/custom.js` 会转发给 `window._wails.dispatchWailsEvent` |
| `GET /health` | 健康检查 |
| `POST /debug/emit?name=debug:test&data=hi` | 仅用于验证事件通道，触发一次 `App.emit` |

事件通道由 `App.emit` 同时投递给原生窗口和调试桥。`cmd:log`、`run:exit`、`ai:*` 都会
实时出现在浏览器里。

## 验证示例

```bash
# 1) 健康检查
curl -s http://127.0.0.1:9246/health

# 2) 调 RuntimeInfo（methodID 来自 frontend/bindings/.../app.ts）
curl -s -X POST http://127.0.0.1:9246/wails/runtime \
  -H 'Content-Type: application/json' \
  -d '{"object":0,"method":0,"args":{"call-id":"t1","methodID":1014147495,"args":[]}}'
# => {"mode":"desktop","version":"0.1.1"}

# 3) 事件流：另开一个终端
curl -N http://127.0.0.1:9246/wails/events
curl -X POST 'http://127.0.0.1:9246/debug/emit?name=debug:test&data=hi'
# => data: {"name":"debug:test","data":"hi"}
```

## 用它复现「更改保存位置」崩溃

1. 按上面的方式启动调试构建（本地桌面或 Xvfb 都可以）。
2. 浏览器打开页面，点「新建项目」→「更改保存位置」。
3. 浏览器会发起 `ChooseDirectory` 调用，进入真实 GTK 代码：
   - schema 缺失：`gtk_file_dialog_new()` 触发 `GLib-GIO-ERROR`，进程 `SIGABRT`，
     浏览器侧表现为请求断开、应用日志出现 `Settings schema ... is not installed`，
     退出码 133；
   - schema 正常：GTK 对话框在**应用进程的 `DISPLAY`** 上打开，浏览器里的 Promise
     等待用户选择/取消。

> **不要在与自己桌面共用的会话里跑对话框用例。** UOS/Deepin 的 GTK 文件对话框可能被
> 委托给 `dde-select-dialog-x11`，即使应用跑在 Xvfb 上，对话框也可能出现在真实桌面上。
> 自动化测试请用独立测试用户/虚拟机/会话；仅验证非对话框路径时没有这个问题。
>
> 在无 DDE 的 CI 里可以用 `Xvfb` + `dbus-run-session`，但 GTK 的内置对话框在裸 Xvfb
> 下可能只有一个 1x1 的隐藏窗口；此时仍可用「进程是否 abort / 请求是否断开」作为
> schema 回归信号，不要依赖截图。

## 安全边界

- 只监听 `127.0.0.1`，不提供 TLS/认证，**不要**把端口转发到外网。
- `POST /wails/runtime` 校验 `Origin`：无 `Origin`（curl/测试客户端）放行，其它网页的
  跨站请求返回 403。
- 仅 `-tags debug` 编译；`-tags production` 与默认 `go build` 都不含调试桥（可用
  `strings <产物> | grep 浏览器调试端` 验证为空）。
- 调试构建会启用 WebKit devtools，二进制也更大，不要用于发布。

## 限制

- HTTP 层直接复用 Wails 的 `HTTPTransport`，chunked body 和错误格式与 WebView 内一致。
- 不做静态资源压缩/缓存，刷新即重新读取内嵌文件。
- 调试桥依赖 `ServiceStartup` 在窗口创建后启动；如果应用启动即崩溃，桥不会出现。

## 与 server 模式的区别

| | `-tags server` | `-tags debug`（桌面） |
| --- | --- | --- |
| 后端 | HTTP + WebSocket | HTTP + SSE，进程内仍是 GTK 桌面应用 |
| 原生文件对话框 | 无（no-op 桩） | 有，真实 GTK |
| 浏览器可连 | 是 | 是（仅本机） |
| 用途 | 无头部署/远程 UI | 本机调试、真实对话框回归 |
