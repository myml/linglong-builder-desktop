// Wails v3 backend bridge. Falls back to a browser-only experience when the
// Wails runtime is not present (e.g. running `npm run dev` in a plain browser).
//
// v3 不再注入 v2 的 window.go / window.runtime 全局对象，改为：
//   - 方法绑定：由 `wails3 generate bindings` 生成到 frontend/bindings/，此处
//     通过 `import { App } from '../../bindings/linglong-builder-desktop'` 调用
//   - 事件：使用 @wailsio/runtime 的 Events.On
//   - 后端可用性：判断 window._wails 是否存在（desktop 与 server 模式都有，
//     纯浏览器 dev 没有）。⚠️ 不要用 @wailsio/runtime 的 System.IsDesktop()：
//     server 模式不注入 window._wails.environment，会导致它误判为 false。

import { App } from '../../bindings/linglong-builder-desktop'
import type { DirEntry } from '../../bindings/linglong-builder-desktop'
import { Events } from '@wailsio/runtime'
import { generateYaml, profileContent } from './generate'
import type { BuilderState } from './types'

// Wails 在 desktop 与 server 模式下都会向 window 注入 _wails 对象
// （server 模式只注入 invoke/clientId 等，不注入 environment）。
declare global {
  interface Window {
    _wails?: Record<string, unknown>
  }
}

export type { DirEntry } from '../../bindings/linglong-builder-desktop'

export type RuntimeMode = 'desktop' | 'server' | 'browser'

/**
 * 当前是否有 Wails 后端可调用（desktop 或 server 模式都为 true，纯浏览器 dev 为 false）。
 * 判断依据是 window._wails 注入对象存在与否——注意不要用 System.IsDesktop()，
 * 因为 server 模式下它没有注入 environment，会错误返回 false（详见文件头注释）。
 */
export function hasWailsBackend(): boolean {
  return typeof window !== 'undefined' && !!window._wails
}

/**
 * 查询后端运行模式：
 * - desktop：桌面版（有原生窗口，可用系统对话框）
 * - server：服务端模式（headless HTTP 服务，无原生窗口，需用目录浏览列表替代对话框）
 * - browser：纯浏览器模式（无 Wails 后端）
 *
 * System.IsDesktop()/IsServer() 在 server 模式下都会误判（见文件头注释），
 * 因此必须显式走后端查询才能区分 desktop 与 server。
 */
export async function runtimeMode(): Promise<RuntimeMode> {
  try {
    const info = (await App.RuntimeInfo()) ?? {}
    return info['mode'] === 'server' ? 'server' : 'desktop'
  } catch {
    return 'browser'
  }
}

/** 查询应用版本号；浏览器模式或调用失败时返回空串。 */
export async function appVersion(): Promise<string> {
  try {
    const info = (await App.RuntimeInfo()) ?? {}
    return info['version'] ?? ''
  } catch {
    return ''
  }
}

/** 列出目录 dir 下的一级子项（目录优先、按名称排序）。浏览器模式返回空列表。 */
export async function listDirectory(dir: string): Promise<DirEntry[]> {
  if (!hasWailsBackend()) return []
  try {
    return (await App.ListDirectory(dir)) ?? []
  } catch {
    return []
  }
}

export interface ToolStatus {
  available: boolean
  version: string
  message: string
}

/** 后端返回的一个模板：ID 为模板目录名，yaml 为目录内 linglong.yaml 内容。 */
export interface TemplateInfo {
  id: string
  yaml: string
}

/**
 * 一条最近打开/创建的项目记录。
 * name 为项目目录名；id / description 由后端现场读取项目 linglong.yaml 的
 * package.id / package.description 得到，可能为空字符串（项目还没写清单时）。
 */
export interface RecentProject {
  dir: string
  name: string
  id: string
  description: string
  updatedAt: number
}

/**
 * 订阅后端实时日志事件（cmd:log）。后端每推出命令输出的一行就会触发一次，
 * 回调收到 (logType, line)，logType 取值 build / run / export。
 * 返回取消订阅函数；浏览器模式（无 Wails runtime）下为空操作。
 *
 * v3 的 Go 端 `app.Event.Emit("cmd:log", logType, line)` 会以数组形式把
 * 多个 data 参数传给前端，这里把 `ev.data` 解包回 (logType, line)。
 */
export function subscribeCommandLog(
  onLog: (logType: string, line: string) => void,
): () => void {
  if (!hasWailsBackend()) return () => {}
  const off = Events.On('cmd:log', (ev) => {
    const data = ev.data
    const [logType, line] = Array.isArray(data)
      ? data
      : [data == null ? '' : String(data), '']
    onLog(String(logType ?? ''), String(line ?? ''))
  })
  return off
}

/**
 * Resolve the user's home directory via the backend so paths are absolute and
 * never rely on a literal "~" prefix. Returns '' when the Wails backend is not
 * present (plain browser mode).
 */
export async function getHomeDir(): Promise<string> {
  if (hasWailsBackend()) {
    try {
      return (await App.HomeDir() || '').trim()
    } catch {
      // fall through to browser fallback
    }
  }
  return ''
}

/** Check whether the local ll-builder tool is installed. */
export async function checkTool(): Promise<ToolStatus> {
  if (hasWailsBackend()) {
    try {
      const status = (await App.CheckTool()) ?? {}
      return {
        available: Boolean(status.available),
        version: String(status.version ?? ''),
        message: String(status.message ?? ''),
      }
    } catch {
      // fall through to browser fallback
    }
  }
  return {
    available: false,
    version: '',
    message: '当前为浏览器模式，未检测到 Wails 后端，无法调用 ll-builder。',
  }
}

/** 从后端获取模板列表（每个模板的 id + linglong.yaml 内容）。浏览器模式返回空列表。 */
export async function listTemplates(): Promise<TemplateInfo[]> {
  if (hasWailsBackend()) {
    try {
      return (await App.ListTemplates()) ?? []
    } catch {
      // fall through to browser fallback
    }
  }
  return []
}

/**
 * 把整个模板目录复制进 projectDir（项目目录）内，返回项目目录绝对路径。
 * 浏览器模式无法写磁盘，会抛错。
 */
export async function applyTemplateDir(templateId: string, projectDir: string): Promise<string> {
  if (hasWailsBackend()) {
    return App.ApplyTemplate(templateId, projectDir)
  }
  throw new Error('当前为浏览器模式，无法把模板目录复制到磁盘。')
}

/** 最近打开/创建的项目列表（浏览器模式返回空）。 */
export async function listRecentProjects(): Promise<RecentProject[]> {
  if (hasWailsBackend()) {
    try {
      return (await App.ListRecentProjects()) ?? []
    } catch {
      // fall through to browser fallback
    }
  }
  return []
}

/** 在根目录 projectDir 下创建名为 name 的新项目子目录，返回绝对路径。 */
export async function createProject(projectDir: string, name: string): Promise<string> {
  if (hasWailsBackend()) {
    return App.CreateProject(projectDir, name)
  }
  throw new Error('当前为浏览器模式，无法创建项目目录。')
}

/**
 * 导入项目：把 gitUrl 克隆到根目录 projectDir 下的 name 子目录
 * （name 留空则自动取 Git 地址最后一段作为项目名），克隆后若仓库没有
 * linglong.yaml 会自动补一个空模板，返回项目目录绝对路径。
 */
export async function importProject(projectDir: string, gitUrl: string, name: string): Promise<string> {
  if (hasWailsBackend()) {
    return App.ImportProject(gitUrl, projectDir, name)
  }
  throw new Error('当前为浏览器模式，无法克隆 Git 仓库。')
}

/** 打开已有项目目录（目录内需有 linglong.yaml），返回绝对路径。 */
export async function openProject(dir: string): Promise<string> {
  if (hasWailsBackend()) {
    return App.OpenProject(dir)
  }
  throw new Error('当前为浏览器模式，无法打开项目目录。')
}

/** 弹出系统目录选择框选择已有项目目录，取消时返回空字符串。 */
export async function openProjectDialog(): Promise<string> {
  if (hasWailsBackend()) {
    return App.OpenProjectDialog()
  }
  return ''
}

/** 弹出系统目录选择框选择保存位置，取消时返回空字符串。 */
export async function chooseDirectory(): Promise<string> {
  if (hasWailsBackend()) {
    return App.ChooseDirectory()
  }
  return ''
}

/** 读取项目目录中的 linglong.yaml 内容。 */
export async function readProject(dir: string): Promise<string> {
  if (hasWailsBackend()) {
    return App.ReadProject(dir)
  }
  throw new Error('当前为浏览器模式，无法读取项目目录。')
}

/** 检查目录下是否存在 linglong.yaml（服务端模式目录弹窗确认前校验有效项目用）。 */
export async function hasLinglongYaml(dir: string): Promise<boolean> {
  if (hasWailsBackend()) {
    try {
      return Boolean(await App.HasLinglongYaml(dir))
    } catch {
      return false
    }
  }
  return false
}

/** 把 yaml 内容写入项目目录，返回文件绝对路径。 */
export async function saveProject(dir: string, content: string): Promise<string> {
  if (hasWailsBackend()) {
    return App.SaveProject(dir, content)
  }
  throw new Error('当前为浏览器模式，无法写入项目目录。')
}

/** 把 profile 内容写入项目目录（空内容时删除已有 profile）。 */
export async function saveProfile(dir: string, profile: string): Promise<string> {
  if (hasWailsBackend()) {
    return App.SaveProfile(dir, profile)
  }
  throw new Error('当前为浏览器模式，无法写入 profile 文件。')
}

/** 用系统默认文件管理器打开项目目录。 */
export async function openProjectDir(dir: string): Promise<string> {
  if (hasWailsBackend()) {
    return App.OpenProjectDir(dir)
  }
  throw new Error('当前为浏览器模式，无法调用系统文件管理器。')
}

/** 用系统默认文件管理器打开项目目录，并选中 linglong.yaml。 */
export async function revealProjectFile(dir: string): Promise<string> {
  if (hasWailsBackend()) {
    return App.RevealProjectFile(dir)
  }
  throw new Error('当前为浏览器模式，无法调用系统文件管理器。')
}

async function syncProfile(dir: string, state: BuilderState): Promise<void> {
  const profile = profileContent(state)
  if (hasWailsBackend()) {
    try {
      await App.SaveProfile(dir, profile)
    } catch {
      // profile 写入失败不阻塞构建
    }
  }
}

/** Run `ll-builder build` on the generated linglong.yaml. debug 为 true 时注入调试环境变量。 */
export async function runBuild(dir: string, state: BuilderState, debug: boolean): Promise<string> {
  const yaml = generateYaml(state)
  if (hasWailsBackend()) {
    await syncProfile(dir, state)
    return App.Build(dir, yaml, debug)
  }
  // Browser fallback: simulate a build.
  return `[浏览器模式] 已生成 linglong.yaml（${yaml.length} 字节）。\n在桌面版中点击「构建」将调用本地 ll-builder build。`
}

/** Run `ll-builder run` to test the generated app. debug 为 true 时注入调试环境变量。 */
/**
 * 停止当前「测试运行」进程（AI 试运行或用户手动运行都会结束）。
 */
export async function stopRun(): Promise<void> {
  if (!hasWailsBackend()) return
  await App.StopRun()
}

/**
 * 订阅「测试运行」进程退出事件：AI 试运行是等 10 秒返回日志、进程继续跑，
 * 真正的退出（用户关窗口/被 stop）通过这个事件通知界面复位。
 */
export function subscribeRunExit(
  onExit: (code: number, message: string) => void,
): () => void {
  if (!hasWailsBackend()) return () => {}
  const off = Events.On('run:exit', (ev) => {
    const data = ev.data
    const [code, message] = Array.isArray(data) ? data : [data, '']
    onExit(Number(code ?? 0), String(message ?? ''))
  })
  return off
}

/** Run `ll-builder run` on the generated linglong.yaml. debug 为 true 时注入调试环境变量。 */
export async function runApp(dir: string, state: BuilderState, debug: boolean): Promise<string> {
  const yaml = generateYaml(state)
  if (hasWailsBackend()) {
    await syncProfile(dir, state)
    return App.Run(dir, yaml, debug)
  }
  // Browser fallback: simulate a run.
  return `[浏览器模式] 已生成 linglong.yaml（${yaml.length} 字节）。\n在桌面版中点击「测试运行」将调用本地 ll-builder run。`
}

/** Run `ll-builder export` on the generated linglong.yaml. debug 为 true 时注入调试环境变量。 */
export async function runExport(dir: string, state: BuilderState, debug: boolean): Promise<string> {
  const yaml = generateYaml(state)
  if (hasWailsBackend()) {
    await syncProfile(dir, state)
    return App.Export(dir, yaml, debug)
  }
  // Browser fallback: trigger a download.
  const blob = new Blob([yaml], { type: 'application/yaml;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = 'linglong.yaml'
  document.body.appendChild(a)
  a.click()
  document.body.removeChild(a)
  URL.revokeObjectURL(url)
  return `[浏览器模式] 已下载 linglong.yaml。\n在桌面版中点击「导出」将调用本地 ll-builder export。`
}

// ---------- AI 服务（OpenAI 兼容接口） ----------

/** AI 对话的一轮消息（与后端 AIChatMessage 对应）。 */
export interface AIChatMessage {
  role: 'user' | 'assistant'
  content: string
}

/** 已保存的 AI 配置视图：API Key 不回传，只用 apiKeySet 表示是否已配置。 */
export interface AISettings {
  baseURL: string
  model: string
  apiKeySet: boolean
}

/** 把后端返回的 map[string]string 转成 AISettings（浏览器模式返回空配置）。 */
function toAISettings(raw: { [_ in string]?: string } | null): AISettings {
  const m = raw ?? {}
  return {
    baseURL: m.baseURL ?? '',
    model: m.model ?? '',
    apiKeySet: m.apiKeySet === 'true',
  }
}

/** 读取已保存的 AI 配置。 */
export async function getAISettings(): Promise<AISettings> {
  if (!hasWailsBackend()) return { baseURL: '', model: '', apiKeySet: false }
  return toAISettings(await App.GetAISettings())
}

/**
 * 保存 AI 配置并返回保存后的视图。apiKey 传空字符串表示沿用已保存的密钥
 * （前端不持有明文，只用于「只改模型不改 Key」）。
 */
export async function saveAISettings(
  baseURL: string,
  apiKey: string,
  model: string,
): Promise<AISettings> {
  if (!hasWailsBackend()) throw new Error('当前为浏览器模式，无法保存 AI 设置。')
  return toAISettings(await App.SaveAISettings(baseURL, apiKey, model))
}

/** 用当前配置发一个最小请求验证连通性；失败也以 ok=false 返回而不是抛错。 */
export async function testAIConnection(): Promise<{ ok: boolean; message: string }> {
  if (!hasWailsBackend()) {
    return { ok: false, message: '当前为浏览器模式，无法测试 AI 连接。' }
  }
  const raw = (await App.TestAIConnection()) ?? {}
  return { ok: raw.ok === 'true', message: raw.message ?? '' }
}

/**
 * 请求 {baseURL}/v1/models 拉取服务端模型列表。apiKey 传空时后端会回退用
 * 已保存的密钥（前端不持有明文）。
 */
export async function listAIModels(baseURL: string, apiKey: string): Promise<string[]> {
  if (!hasWailsBackend()) return []
  return (await App.ListAIModels(baseURL, apiKey)) ?? []
}

/**
 * 与 AI 做多轮对话（右侧边栏）：history 为此前的 user/assistant 消息，
 * 模型可调用 read_file / list_files / write_file / build / export 工具直接
 * 操作当前项目。文本增量走 ai:chunk、思考内容走 ai:reason、工具进度走
 * ai:tool 事件（都带 session），返回本轮最终回复文本。
 * dir / yaml / profile / kind / log 提供当前项目与最近输出作为上下文。
 * notice 为本轮开始前的系统通知（前端自动保存表单后传入，见 App.tsx 的
 * beforeAISend）：后端把它作为 role=system 消息插在用户消息之前，空串表示无通知。
 */
export async function aiChat(
  session: string,
  dir: string,
  yaml: string,
  profile: string,
  kind: string,
  log: string,
  notice: string,
  history: AIChatMessage[],
): Promise<string> {
  if (hasWailsBackend()) {
    return App.AIChat(session, dir, yaml, profile, kind, log, notice, history)
  }
  throw new Error('当前为浏览器模式，无法与 AI 对话。')
}

/**
 * 订阅后端 AI 对话流式事件（ai:chunk）。后端每推送一段增量文本触发一次，
 * 回调收到 (session, text)，session 与 aiChat 传入的一致。
 * 返回取消订阅函数；浏览器模式（无 Wails runtime）下为空操作。
 */
export function subscribeAIChunk(
  onChunk: (session: string, text: string) => void,
): () => void {
  if (!hasWailsBackend()) return () => {}
  const off = Events.On('ai:chunk', (ev) => {
    const data = ev.data
    const [session, text] = Array.isArray(data)
      ? data
      : [data == null ? '' : String(data), '']
    onChunk(String(session ?? ''), String(text ?? ''))
  })
  return off
}

/**
 * 订阅后端 AI「开始执行工具」事件（ai:tool:start）。工具真正跑起来之前推送，
 * 回调收到 (session, toolName)；前端据此把界面切到对应步骤（build → 构建、
 * export → 导出）并进入运行中状态。
 * 返回取消订阅函数；浏览器模式（无 Wails runtime）下为空操作。
 */
export function subscribeAIToolStart(
  onStart: (session: string, toolName: string) => void,
): () => void {
  if (!hasWailsBackend()) return () => {}
  const off = Events.On('ai:tool:start', (ev) => {
    const data = ev.data
    const [session, toolName] = Array.isArray(data)
      ? data
      : [data == null ? '' : String(data), '']
    onStart(String(session ?? ''), String(toolName ?? ''))
  })
  return off
}

/**
 * 订阅后端 AI 工具执行事件（ai:tool）。后端每执行一个工具触发一次，
 * 回调收到 (session, toolName, summary)，summary 为执行结果的短摘要
 * （构建/导出日志已走 cmd:log 推送，这里只展示进度）。
 * 返回取消订阅函数；浏览器模式（无 Wails runtime）下为空操作。
 */
export function subscribeAITool(
  onTool: (session: string, toolName: string, summary: string) => void,
): () => void {
  if (!hasWailsBackend()) return () => {}
  const off = Events.On('ai:tool', (ev) => {
    const data = ev.data
    const [session, toolName, summary] = Array.isArray(data)
      ? data
      : [data == null ? '' : String(data), '', '']
    onTool(
      String(session ?? ''),
      String(toolName ?? ''),
      String(summary ?? ''),
    )
  })
  return off
}

/**
 * AI 通过工具写 linglong.yaml 后，后端按字段比对出的一条变动（ai:config 事件的
 * changes 数组元素）：
 * - field：yaml 字段名（如 package.version）
 * - label：界面展示用的中文字段名（如「版本号」）
 * - step：该字段所在向导步骤（0 基础信息、1 构建环境、2 构建、3 导出）
 * - stateKey：对应 BuilderState 的键名，便于前端定位/高亮
 * - op：新增 add / 修改 update / 删除 remove
 */
export interface AIConfigChange {
  field: string
  label: string
  step: number
  stateKey: string
  op: 'add' | 'update' | 'remove'
}

/** 把后端 event payload 里的一条变动归一化；形状不合法的条目丢弃。 */
function toAIConfigChange(raw: unknown): AIConfigChange | null {
  if (!raw || typeof raw !== 'object') return null
  const m = raw as Record<string, unknown>
  const op = m.op === 'add' ? 'add' : m.op === 'remove' ? 'remove' : 'update'
  const step = Number(m.step)
  return {
    field: String(m.field ?? ''),
    label: String(m.label ?? ''),
    step: Number.isFinite(step) ? step : 0,
    stateKey: String(m.stateKey ?? ''),
    op,
  }
}

/**
 * 订阅后端「AI 改动了 linglong.yaml」事件（ai:config）：payload 为
 * (session, changes)，changes 见 AIConfigChange。后端写盘前会做门禁校验，
 * 通过后把字段级变动推给前端，前端据此切到对应步骤、刷新表单。
 * 返回取消订阅函数；浏览器模式（无 Wails runtime）下为空操作。
 */
export function subscribeAIConfig(
  onConfig: (session: string, changes: AIConfigChange[]) => void,
): () => void {
  if (!hasWailsBackend()) return () => {}
  const off = Events.On('ai:config', (ev) => {
    const data = ev.data
    const [session, rawChanges] = Array.isArray(data) ? data : [data, []]
    const changes = Array.isArray(rawChanges)
      ? rawChanges
          .map((c) => toAIConfigChange(c))
          .filter((c): c is AIConfigChange => c !== null)
      : []
    onConfig(String(session ?? ''), changes)
  })
  return off
}

/**
 * 订阅后端「写盘门禁拦截」事件（ai:gate）：payload 为 (session, gate, message)，
 * gate 为拦截规则标识，message 为给用户看的原因（如「缺少安装脚本」）。
 * AI 的工具写入被拦下时触发，前端在对话里以警示提示行展示。
 * 返回取消订阅函数；浏览器模式（无 Wails runtime）下为空操作。
 */
export function subscribeAIGate(
  onGate: (session: string, gate: string, message: string) => void,
): () => void {
  if (!hasWailsBackend()) return () => {}
  const off = Events.On('ai:gate', (ev) => {
    const data = ev.data
    const [session, gate, message] = Array.isArray(data)
      ? data
      : [data == null ? '' : String(data), '', '']
    onGate(String(session ?? ''), String(gate ?? ''), String(message ?? ''))
  })
  return off
}

/**
 * 订阅 AI 给出的快捷选项（ai:options）：payload 为 (session, options[])，
 * 前端把选项渲染成输入框上方的一排按钮，点一下等于发送该选项文本。
 */
export function subscribeAIOptions(
  onOptions: (session: string, options: string[]) => void,
): () => void {
  if (!hasWailsBackend()) return () => {}
  const off = Events.On('ai:options', (ev) => {
    const data = ev.data
    const [session, options] = Array.isArray(data)
      ? data
      : [data == null ? '' : String(data), []]
    const list = Array.isArray(options) ? options.map((o) => String(o ?? '')).filter(Boolean) : []
    onOptions(String(session ?? ''), list)
  })
  return off
}

/**
 * 订阅后端 AI 推理思考内容事件（ai:reason）。推理模型（如 deepseek-flash）
 * 在给出答案前会先输出 reasoning_content，后端逐段推送到这里。
 * 回调收到 (session, text)，session 与 aiChat 传入的一致。
 * 返回取消订阅函数；浏览器模式（无 Wails runtime）下为空操作。
 */
export function subscribeAIReason(
  onReason: (session: string, text: string) => void,
): () => void {
  if (!hasWailsBackend()) return () => {}
  const off = Events.On('ai:reason', (ev) => {
    const data = ev.data
    const [session, text] = Array.isArray(data)
      ? data
      : [data == null ? '' : String(data), '']
    onReason(String(session ?? ''), String(text ?? ''))
  })
  return off
}
