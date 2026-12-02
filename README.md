# Linglong 工程构建器 · 桌面版 (Wails v3)

基于 [Wails v3](https://v3.wails.io) 的桌面应用，复用纯前端项目的
React + shadcn-ui 界面，并把「构建」「导出」按钮接入本机的
`ll-builder`（如意玲珑构建工具）CLI。

> 已从 Wails v2 升级到 v3，迁移说明见下方「从 v2 升级」一节。

## 功能

- 与纯前端版本相同的 5 步向导（模板 / 基础信息 / 构建环境 / 源码与构建 / 导出）
- 首页：新建 / 导入 / 打开现有项目三个入口；最近项目以卡片展示**项目名、应用 ID、
  应用介绍**（后两项现读项目 `linglong.yaml` 的 `package.id` / `package.description`），
  点击卡片继续编辑
- 启动时检测本机是否安装 `ll-builder`，标题栏显示状态点 + 版本号（如 `ll-builder 1.14.0`；未安装为红点）
- 步骤 4「构建」：把表单生成的 `linglong.yaml` 写入项目目录，
  并调用 `ll-builder build -f linglong.yaml` 在对应目录执行
- 步骤 5「导出」：设置项目目录、保存 yaml、调用 `ll-builder export` 生成 uab
- **表单自动保存**：向导里的改动在停止输入 400ms 后自动写入项目目录的
  `linglong.yaml`；点「首页」时再兜底同步一次（yaml + profile），切步骤或返回首页
  都不会丢编辑。自动保存是整份重写，YAML 注释与表单不承载的字段不会被保留
- **AI 助手侧边栏**：打开项目后右侧自动出现对话栏，可与大模型多轮沟通；
  AI 可调用工具读取/修改项目文件、执行构建与导出（DeepSeek / OpenAI / 通义 /
  本地 Ollama 等 OpenAI 兼容服务）
- **AI 服务设置**：侧边栏右上角 ⚙ 进入，填写 Base URL / 模型（下拉选择，取自
  `/v1/models`）/ API Key；未配置时 ⚙ 显示红色提示，对话栏也会给出配置入口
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
| `GetAISettings() (map)` | 读取 AI 配置（API Key 不回显，仅返回 `apiKeySet`） |
| `SaveAISettings(baseURL, apiKey, model) (map)` | 保存 AI 配置；`apiKey` 留空表示保持已有密钥不变 |
| `ListAIModels(baseURL, apiKey) ([]string)` | 请求 `{base}/v1/models` 拉取可用模型列表（供前端下拉框）；baseURL / apiKey 取表单当前值；列表接口常要求认证，401/403 时提示先填写 API Key |
| `TestAIConnection() (map)` | 用当前配置发最小请求验证连接，返回 `{ok, message}` |
| `AIChat(session, dir, yaml, profile, kind, log, notice, history) (string)` | 右侧边栏的多轮对话：`history` 为 `[{role, content}]`（user/assistant），携带项目上下文；`notice` 非空时作为 `role: system` 消息插在用户消息之前（前端自动保存表单后的系统通知）；AI 可调用 8 个工具（read_file / list_files / write_file / build / export / run / stop / suggest）自主排查修复，文本增量经 `ai:chunk`、思考内容经 `ai:reason`、工具进度经 `ai:tool`（开始经 `ai:tool:start`）、快捷选项经 `ai:options`、配置字段变动经 `ai:config`、写入门禁拦截经 `ai:gate` 事件推送，返回本轮回复文本 |
| `StopRun() (error)` | 结束当前「测试运行」进程（`ll-builder run` 及其 ll-box 容器进程）；AI 试运行与手动运行共用同一套运行态 |

前端通过 `frontend/src/lib/backend.ts` 封装调用：
- 方法绑定从 `frontend/bindings/linglong-builder-desktop/` 导入（`import { App } from '../../bindings/linglong-builder-desktop'`）
- 后端是否可调用用 `hasWailsBackend()`（检查 `window._wails`）判断；
  区分桌面 / 无头服务端模式用后端 `RuntimeInfo()`（`System.IsDesktop()`
  在服务端模式下不可靠，详见 `backend.ts` 文件头注释）
- 命令实时日志用 `Events.On('cmd:log', ...)`，后端 `app.Event.Emit("cmd:log", logType, line)`
- AI 分析增量用 `Events.On('ai:chunk', ...)`，后端 `app.Event.Emit("ai:chunk", session, text)`；
  AI 工具执行进度用 `Events.On('ai:tool', ...)`，后端 `app.Event.Emit("ai:tool", session, toolName, summary)`，
  `session` 由前端生成，用于把流式片段路由到对应的一次分析
- AI 改动 `linglong.yaml` 后用 `Events.On('ai:config', ...)` 推送字段级变动
  `(session, [{field, label, step, stateKey, op}])`，前端据此切到对应步骤并刷新表单；
  写入被门禁拦截时用 `Events.On('ai:gate', ...)` 推送 `(session, gate, message)`
- 非桌面环境（纯浏览器）自动回退为浏览器模式

## AI 助手

### 右侧 AI 对话栏

打开项目（新建 / 导入 / 打开 / 最近项目）后，右侧会自动出现 **AI 助手** 对话栏：
可以直接和多轮沟通，例如「帮我把 linglong.yaml 的 version 改成 1.0.1 再构建一次」。
AI 会调用工具读取/修改项目文件、执行 `ll-builder` 构建与导出。过程按实际发生顺序
显示：💭 思考过程（每段可折叠）与工具行交替出现，工具行只显示动作与文件名
（如「读取文件 · linglong.yaml」「构建 · 成功」），不展示文件内容。侧边栏可随时
收起（标题栏「AI 助手」按钮重新打开）。

AI 调用 `build` / `export` 工具时，界面会自动切到对应的「构建」/「导出」步骤：
按钮变成「构建中…」/「导出中…」并禁用，对话里出现「⏳ build 执行中…」行，
`cmd:log` 的实时输出直接写入该步骤的日志区，首尾带 `[AI] ── 第 N 次构建开始 ──` /
`[AI] ── 第 N 次构建结束：成功（4.2s）──` 标记；一轮对话结束（含中断/报错）时兜底
复位按钮状态，不会卡在运行中。

AI 还可以调用 `suggest(options)` 给用户一排**快捷选项按钮**（显示在输入框上方，例如
「继续」「可以」「使用方案 A」）：点一下就等于把该选项作为用户消息发出去；如果用户不点
而是自己输入并发送，这些按钮会立即清空。

AI 调用 `run` 工具（试运行）时：界面同样跳到「导出」步骤，按钮变「运行中…」并出现
「停止运行」按钮，日志实时写入导出输出区。`run` 只等 `seconds` 秒（默认 10，范围
5-30）就把这段时间的运行日志返回给模型，**应用进程保持运行不退出**——模型既能判断
「应用能否正常启动」，又不会被常驻的 GUI 进程挡住整轮对话；需要结束时调用 `stop`
工具（或点「停止运行」）。运行成功一次即解锁「导出」按钮（等价于手动测试运行）。

`build` / `export` / `run` / `stop` 的**工具返回值统一为「状态码 + 结论 + 日志」**：

```
exit_code: 0
message: 导出成功，产物：cn.org.linyaps.demo_1.0.0.0_x86_64_main.uab

--- 日志 ---
...
```

`exit_code` 为 0 是成功、非 0 是失败、-1 表示命令无法启动；`message` 是给模型的一句
结论（构建成功 / 导出失败 / 应用启动成功仍在运行 / 应用启动后异常退出…），日志只用于
定位细节。`run` 在进程自己退出时**立刻返回**（不会白等满 `seconds`），只有进程一直
不退出才等到秒数上限。

### linglong.yaml 的写入保护

AI 用 `write_file` 写 `linglong.yaml` 时，后端在落盘前依次做三步，任何一步不通过都
**不落盘**，返回 `status: blocked` + 门禁名（`gate`），并通过 `ai:gate` 通知前端：

1. **校验**（`yaml_syntax` / `required_fields`）：YAML 语法、单文档、必需字段
   （`version`、`package.id/name/version`、`base`）与字段类型（`build` 为字符串、
   `command` 为字符串数组或标量、`builder_ui.script.*` 为字符串）。
2. **语义 diff 门禁**：按字段目录对比新旧文件（忽略键顺序、引号风格、CRLF、块标量
   末尾换行、`command` 标量/数组写法，严格区分「键缺失」与「键存在但为空」）：

   | 门禁 | 触发条件 | 处理 |
   | --- | --- | --- |
   | `unknown_key` | `builder_ui` 下出现白名单外的键（允许 `script` / `env_vars` / `pre_exec` / `name` / `description` / `order`），或顶层出现 `builder-ui`、`builderUI` 这类自造键 | 拦截，并提示最接近的合法键（如 `envVars` → `env_vars`） |
   | `lost_field` | 旧文件里非空的 `builder_ui.script.build/install`、`env_vars`、`pre_exec` 在新内容里**键缺失** | 拦截；确实要清空时请显式写空串（`env_vars: ""`） |
   | `protected_change` | 删除整个 `builder_ui` 段，或修改/删除 `package.id` | 拦截 |
   | `no_change` | 字段没有变化、只有注释或格式变化 | 拦截，并说明注释不会被保留 |

   旧项目（没有 `builder_ui`、只有顶层 `build`）改为由 `builder_ui` 维护时，后端会把旧
   顶层 `build` 自动迁移进 `builder_ui.script.build`，不会丢脚本；显式写 `script.build: ""`
   则按主动清空处理。
3. **归一化**：顶层 `build` 按 `builder_ui.script.build` + `script.install`（+ `env_vars` /
   `pre_exec` 对应的 profile 段）重新合成，其余字段与注释原样保留（yaml Node 局部替换）。
   所以模型只需改 `builder_ui`，不必维护顶层 `build`；如果它直接改了顶层 `build`，工具
   返回会明确告知「**未生效（已被覆盖）**」。

返回给模型的格式：成功是 `status: ok` + `changed`（逐项「标签（规范 key）：旧→新」）+
`note`；被拦截是 `status: blocked` + `gate` + `message` + `hint`；新内容与磁盘完全一致时
是 `status: noop`（不写盘）。提示词（`prompts/chat.md`）会要求模型先 `read_file` 再整份
写、原样保留未修改字段、用显式空串表达清空，并说明 YAML 注释不会被表单保留（表单保存
时会整份重写文件），要留说明请写在对话、脚本内部注释或项目根目录的 `BUILD_NOTES.md`。

### 表单自动保存

向导表单没有独立「保存」按钮：用户改动后 400ms 防抖把表单生成的 `linglong.yaml`
整份写入项目目录（与 profile 的保存节奏一致）；点「首页」时再同步兜底一次
（`linglong.yaml` + `profile`），因此切步骤、返回首页都不会丢编辑（关窗口前 400ms
内的改动仍可能来不及落盘）。
打开项目、以及 AI 改盘后重新读盘属于程序化填充，不会触发自动保存，避免把
「解析后再生成」的规范化内容立刻写回磁盘。

自动保存与构建时的写入一样是**整份重写**：YAML 注释、以及表单不承载的字段
不会被保留（要留说明请写在脚本内部注释、对话或项目根目录的 `BUILD_NOTES.md`）。
写盘失败会在页面顶部提示（同一原因只提示一次），表单内容仍保留在内存。

发消息给 AI 前仍会再比较一次「表单生成的 yaml」与「磁盘快照」，不一致就先写盘
（通常已由自动保存完成），并把一条系统通知（`AIChat` 的 `notice` 参数）作为
`role: system` 消息插在用户消息之前，让模型知道磁盘已与表单同步。

AI 写盘成功后，后端推 `ai:config`（字段级变动 + 所在向导步骤）：前端自动切到对应步骤
（0 基础信息 / 1 构建环境 / 2 构建 / 3 导出）、顶部提示「AI 修改了：…」、并重新读取
`linglong.yaml` 刷新表单。提示里的字段名是**可点击链接**：点击会跳到该字段所在步骤
（高级视图专属字段会自动展开高级视图），滚动到对应控件并短暂高亮/聚焦；提示条吸顶，
连续点击多个字段时不会滚出视口。被门禁拦截时推 `ai:gate`，对话里显示「⛔ 写入拦截：…」提示
（同一轮同一原因只显示一次），用户能看到 AI 被拦的原因，而不是只见它反复重试。

因为 run 的 `exit_code: 0` 有两种相反含义（还在跑 / 正常退出），`run` / `stop` 的返回
额外带一行 `status`：`running`（没有退出、仍在运行）、`exited`（自己退出，配合
exit_code 判断正常/异常）、`stopped`（被 stop 停掉）、`not_running`、`error`。
`status: running` 时 `message` 会明确写「应用没有退出，仍在运行…**不代表应用已经退出**」。

进程管理：`ll-builder run` 会自己 `setpgid` 脱离父进程组，所以停止时除了
`kill(-pgid)` 还会扫描 `/proc` 精确结束本项目的 `ll-builder run` 及其子孙（ll-box
容器），并在下次 `run` 前清理残留，避免孤儿容器堆积；`build` / `export` 前也会先
停掉正在运行的应用（共用缓存目录）。`run:exit` 事件用于把「运行中」状态复位，
并把「被 stop 结束」与「自己崩溃」区分开（前者不算启动失败）。

对话上下文包含当前表单生成的 `linglong.yaml`、构建脚本/环境变量与最近一次构建或
导出输出（各截断到上限）；每次对话前会把表单的环境变量同步成项目目录里的 profile，
保证 AI 执行的构建与向导按钮行为一致。

### AI 服务设置

从右侧 AI 助手栏右上角 ⚙ 进入设置页（未配置时该按钮显示红色圆点提示）。设置项：

- **配置**：Base URL + 模型 + API Key（可选，本地 Ollama 可不填），保存到
  `~/.config/linglong-builder-desktop/ai.json`（权限 0600，Key 不回显）。
  Base URL 兼容三种写法：完整 `…/chat/completions`、以 `/v1` 结尾、或裸域名
  （如 `https://api.deepseek.com`，会自动补 `/v1/chat/completions`）。
  **模型是下拉框**：点「获取模型列表」从该服务的 `/v1/models` 拉取可选模型
  （进入页面时若已配置 base_url 会自动拉一次）；部分服务的列表接口要求认证，
  未填 API Key 会提示先填写；前端不持有已保存的 Key，因此「刷新模型列表」在
  Key 输入框留空时会用配置文件里已保存的 Key（保存后即时刷新不会误报 401）。
  列表拉不到（如特殊端点）时可选「✏️ 自定义
  模型名…」手动输入。
- **流式输出**：协议层（SSE 流式、function calling、推理模型的
  `reasoning_content`、JSON 回退）由 [go-openai](https://github.com/sashabaranov/go-openai)
  客户端库处理，兼容 DeepSeek / OpenAI / 通义 / Ollama 等各家的实现差异。
  文本增量经 `ai:chunk` 事件实时推送，推理模型的思考内容经 `ai:reason` 事件
  推送（前端以「💭 思考过程」折叠块展示）；个别服务端忽略 `stream:true` 时
  自动回退为普通 JSON 请求。
- **上下文**：日志截取末尾 20000 字符（错误通常在尾部），附当前表单生成的
  `linglong.yaml`（6000 字符内）帮助模型理解配置。
- **工具调用（function calling）**：模型可自主调用 8 个工具迭代修复，
  最多连续调用 12 轮（防止死循环）：

  | 工具 | 作用 |
  | --- | --- |
  | `read_file(path)` | 读取项目目录内文件（linglong.yaml、build.sh、源码等） |
  | `list_files(path)` | 列出项目目录下某子目录的一级条目 |
  | `write_file(path, content)` | 写/覆盖项目目录内文件（用于修复配置）；写 `linglong.yaml` 时走后端语义 diff 门禁（见上一节） |
  | `build(debug)` | 执行 `ll-builder build -f linglong.yaml`，日志实时经 `cmd:log`（build）推送并回传模型 |
  | `export(debug)` | 执行 `ll-builder export -f linglong.yaml`，同上（export） |
  | `run(seconds, debug)` | 试运行 `ll-builder run`，等 `seconds` 秒（默认 10，范围 5–30）返回这段日志；进程保持运行，需结束时调 `stop` |
  | `stop()` | 结束当前正在试运行的应用（含 ll-box 容器进程） |
  | `suggest(options)` | 给用户 1–4 个快捷选项按钮（点一下等于发送该句） |

  提示词放在 `prompts/`（`chat.md`，`go:embed` 嵌入二进制，改提示词无需改代码）。
  系统提示会要求 AI **保留并优先修改 `builder_ui` 扩展段**（`script.build/install`、
  `env_vars`、`pre_exec` 是表单往返用的字段），只修改内容、不整体删除。
  工具循环遵循 OpenAI 协议：assistant 消息（原样带回 `tool_calls`）先于各条
  `role:tool` 结果消息。文件类工具被锁定在项目目录内：拒绝绝对路径、`..`
  逃逸与盘符前缀（`ai.go` 的 `projectPath`）。build / export 工具与向导按钮
  行为一致（同一 `runCommandStream`），分析前前端会先把表单的环境变量/前置
  命令同步成项目目录里的 profile。最终答案只包含结论轮文本，各工具轮的过程
  旁白不混入。
- **服务器模式**：AI 功能不依赖图形界面（无对话框调用），`-tags server`
  无头模式下同样可用——配置读写、模型调用、8 个工具（含 `ll-builder` 执行）
  与 `ai:chunk` / `ai:reason` / `ai:tool` / `ai:config` / `ai:gate` 事件推送（走 websocket）
  均与桌面模式一致。
- 浏览器模式（无 Wails 后端）下 AI 页可用但无法调用后端，会给出提示。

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

### 2.1 桌面后端 + 浏览器调试桥（`-tags debug`）

如果不想跑 Vite dev server，或想在**打包后的桌面构建**里复现问题（例如 GTK 文件对话框
崩溃），可以用 `-tags debug` 调试桥：桌面进程会额外监听一个仅本机的 HTTP 端口，浏览器
打开后所有 `App.*` 调用、事件、原生对话框都走真实后端：

```bash
go build -tags debug -o /tmp/linglong-builder-debug .
/tmp/linglong-builder-debug
# 浏览器打开 http://127.0.0.1:9246/
```

端口用 `LLBUILDER_DEBUG_BRIDGE_PORT` 修改，`LLBUILDER_DEBUG_BRIDGE=0` 可禁用。详细说明、
安全边界和对话框测试注意事项见 [docs/debug-bridge.md](docs/debug-bridge.md)。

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
- **生成器不可用时的兜底**：`wails3 generate bindings` 依赖 `go list` 解析
  `github.com/wailsapp/wails/v3/internal` 根包，在 `GOFLAGS=-mod=mod` 的环境下会
  失败（该包在 v3 模块里没有根级 .go 文件）。绑定 ID 是确定性的——
  `hash.Fnv("main.App.<Method>")`（FNV-1a 32 位），可手写 `frontend/bindings/.../app.ts`
  的 `$Call.ByID(<id>, ...)` 而无需生成器，Go 运行时会用同一哈希从反射匹配方法。
- WebKitGTK 窗口对 HMR 的可靠性有限：改动 Go / 前端后，建议重启 `wails3 dev`，
  或直接刷新第 2 节的浏览器页面

## 自动化测试

集成测试按 L0–L5 分层：L0 Go 单测、L1 调试桥 HTTP/SSE、L2 浏览器 UI 冒烟、L3 `-tags server` smoke、L4 真实 `ll-builder`、L5 GTK 对话框/schema 回归。

```bash
task test              # L0
task test:integration  # L1 + L2
task test:server       # L3
task test:real         # L4，慢，默认手动/夜间
task test:dialog       # L5，默认手动/夜间
task test:nightly      # L3 + L4 + L5
```

L1/L2/L3 都会分别覆盖两种运行形态：普通桌面（`LINGLONG_APPID` 为空，直接调用 `ll-builder`）和玲珑包（`LINGLONG_APPID` 非空，走 `systemd-run` → `host-run.sh`）。测试用 fake `systemd-run` + 真实 `host-run.sh` 验证宿主桥，不需要真实容器；L4 的真实构建目前只跑普通桌面模式。

L2 用 Node 内置 test runner + `playwright-core` 复用现有 Chrome，不额外下载 Chromium。需要 GTK 的脚本默认总是启动私有 Xvfb，不会在真实桌面弹窗；设置 `E2E_USE_REAL_DISPLAY=1` 才复用当前 `DISPLAY`。详细依赖、环境变量和 CI 分层见 [docs/testing.md](docs/testing.md)。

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
├── main.go / app.go / ai.go  # Wails v3 入口、ll-builder 后端服务、AI 助手（对话 + 工具）
├── e2e/                      # Go 端 L1/L3/L4/L5 测试、fake ll-builder / systemd-run
├── scripts/                  # e2e-debug / e2e-server / e2e-real / e2e-dialog
├── Taskfile.yml              # v3 项目配置（APP_NAME / BIN_DIR / VITE_PORT）
├── build/                    # v3 构建配置（config.yml）与各平台打包资源
├── templates/                # 项目模板（dtk6-cmake 等，嵌入二进制）
├── prompts/                  # AI 提示词（chat.md 侧边栏对话，go:embed 嵌入二进制）
└── frontend/                 # React + Vite + shadcn-ui 前端
    ├── bindings/             # wails3 generate bindings 生成的前端绑定
    ├── e2e/                  # L2 Node + playwright-core UI 冒烟
    └── src/lib/backend.ts    # 前端 <-> 后端桥接（含浏览器降级）
```
