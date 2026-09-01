// Wails v3 backend bridge. Falls back to a browser-only experience when the
// Wails runtime is not present (e.g. running `npm run dev` in a plain browser).
//
// v3 不再注入 v2 的 window.go / window.runtime 全局对象，改为：
//   - 方法绑定：由 `wails3 generate bindings` 生成到 frontend/bindings/，此处
//     通过 `import { App } from '../../bindings/linglong-builder-desktop'` 调用
//   - 事件：使用 @wailsio/runtime 的 Events.On
//   - 桌面环境检测：@wailsio/runtime 的 System.IsDesktop()（检测 window._wails）

import { App } from '../../bindings/linglong-builder-desktop'
import { Events, System } from '@wailsio/runtime'
import { generateYaml, profileContent } from './generate'
import type { BuilderState } from './types'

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

/** 一条最近打开/创建的项目记录。 */
export interface RecentProject {
  dir: string
  name: string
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
  if (!System.IsDesktop()) return () => {}
  const off = Events.On('cmd:log', (ev) => {
    const data = ev.data
    const [logType, line] = Array.isArray(data)
      ? data
      : [data == null ? '' : String(data), '']
    onLog(String(logType ?? ''), String(line ?? ''))
  })
  return off
}

export function isDesktop(): boolean {
  return typeof window !== 'undefined' && System.IsDesktop()
}

/**
 * Resolve the user's home directory via the backend so paths are absolute and
 * never rely on a literal "~" prefix. Returns '' when the Wails backend is not
 * present (plain browser mode).
 */
export async function getHomeDir(): Promise<string> {
  if (System.IsDesktop()) {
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
  if (System.IsDesktop()) {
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
  if (System.IsDesktop()) {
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
  if (System.IsDesktop()) {
    return App.ApplyTemplate(templateId, projectDir)
  }
  throw new Error('当前为浏览器模式，无法把模板目录复制到磁盘。')
}

/** 最近打开/创建的项目列表（浏览器模式返回空）。 */
export async function listRecentProjects(): Promise<RecentProject[]> {
  if (System.IsDesktop()) {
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
  if (System.IsDesktop()) {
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
  if (System.IsDesktop()) {
    return App.ImportProject(projectDir, gitUrl, name)
  }
  throw new Error('当前为浏览器模式，无法克隆 Git 仓库。')
}

/** 打开已有项目目录（目录内需有 linglong.yaml），返回绝对路径。 */
export async function openProject(dir: string): Promise<string> {
  if (System.IsDesktop()) {
    return App.OpenProject(dir)
  }
  throw new Error('当前为浏览器模式，无法打开项目目录。')
}

/** 弹出系统目录选择框选择已有项目目录，取消时返回空字符串。 */
export async function openProjectDialog(): Promise<string> {
  if (System.IsDesktop()) {
    return App.OpenProjectDialog()
  }
  return ''
}

/** 弹出系统目录选择框选择保存位置，取消时返回空字符串。 */
export async function chooseDirectory(): Promise<string> {
  if (System.IsDesktop()) {
    return App.ChooseDirectory()
  }
  return ''
}

/** 读取项目目录中的 linglong.yaml 内容。 */
export async function readProject(dir: string): Promise<string> {
  if (System.IsDesktop()) {
    return App.ReadProject(dir)
  }
  throw new Error('当前为浏览器模式，无法读取项目目录。')
}

/** 把 yaml 内容写入项目目录，返回文件绝对路径。 */
export async function saveProject(dir: string, content: string): Promise<string> {
  if (System.IsDesktop()) {
    return App.SaveProject(dir, content)
  }
  throw new Error('当前为浏览器模式，无法写入项目目录。')
}

/** 把 profile 内容写入项目目录（空内容时删除已有 profile）。 */
export async function saveProfile(dir: string, profile: string): Promise<string> {
  if (System.IsDesktop()) {
    return App.SaveProfile(dir, profile)
  }
  throw new Error('当前为浏览器模式，无法写入 profile 文件。')
}

/** 用系统默认文件管理器打开项目目录。 */
export async function openProjectDir(dir: string): Promise<string> {
  if (System.IsDesktop()) {
    return App.OpenProjectDir(dir)
  }
  throw new Error('当前为浏览器模式，无法调用系统文件管理器。')
}

async function syncProfile(dir: string, state: BuilderState): Promise<void> {
  const profile = profileContent(state)
  if (System.IsDesktop()) {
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
  if (System.IsDesktop()) {
    await syncProfile(dir, state)
    return App.Build(dir, yaml, debug)
  }
  // Browser fallback: simulate a build.
  return `[浏览器模式] 已生成 linglong.yaml（${yaml.length} 字节）。\n在桌面版中点击「构建」将调用本地 ll-builder build。`
}

/** Run `ll-builder run` to test the generated app. debug 为 true 时注入调试环境变量。 */
export async function runApp(dir: string, state: BuilderState, debug: boolean): Promise<string> {
  const yaml = generateYaml(state)
  if (System.IsDesktop()) {
    await syncProfile(dir, state)
    return App.Run(dir, yaml, debug)
  }
  // Browser fallback: simulate a run.
  return `[浏览器模式] 已生成 linglong.yaml（${yaml.length} 字节）。\n在桌面版中点击「测试运行」将调用本地 ll-builder run。`
}

/** Run `ll-builder export` on the generated linglong.yaml. debug 为 true 时注入调试环境变量。 */
export async function runExport(dir: string, state: BuilderState, debug: boolean): Promise<string> {
  const yaml = generateYaml(state)
  if (System.IsDesktop()) {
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
