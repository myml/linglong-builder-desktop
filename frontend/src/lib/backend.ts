// Wails backend bridge. Falls back to a browser-only experience when the
// Wails runtime is not present (e.g. running `npm run dev` in a plain browser).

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

// Wails injects window.go with the bound App methods.
type WailsApp = {
  CheckTool?: () => Promise<ToolStatus>
  HomeDir?: () => Promise<string>
  SaveProject?: (dir: string, content: string) => Promise<string>
  SaveProfile?: (dir: string, profile: string) => Promise<string>
  OpenProjectDir?: (dir: string) => Promise<string>
  Build?: (dir: string, content: string, debug: boolean) => Promise<string>
  Run?: (dir: string, content: string, debug: boolean) => Promise<string>
  Export?: (dir: string, content: string, debug: boolean) => Promise<string>
  ListTemplates?: () => Promise<TemplateInfo[]>
  ApplyTemplate?: (templateId: string, projectDir: string) => Promise<string>
  ListRecentProjects?: () => Promise<RecentProject[]>
  CreateProject?: (projectDir: string, name: string) => Promise<string>
  OpenProject?: (dir: string) => Promise<string>
  OpenProjectDialog?: () => Promise<string>
  ChooseDirectory?: () => Promise<string>
  ReadProject?: (dir: string) => Promise<string>
}

declare global {
  interface Window {
    go?: { main?: { App?: WailsApp } }
    runtime?: {
      EventsOn?: (eventName: string, callback: (...args: unknown[]) => void) => unknown
      EventsOff?: (eventName: string) => void
    }
  }
}

/**
 * 订阅后端实时日志事件（cmd:log）。后端每推出命令输出的一行就会触发一次，
 * 回调收到 (logType, line)，logType 取值 build / run / export。
 * 返回取消订阅函数；浏览器模式（无 Wails runtime）下为空操作。
 */
export function subscribeCommandLog(
  onLog: (logType: string, line: string) => void,
): () => void {
  const rt = window.runtime
  if (!rt?.EventsOn) return () => {}
  rt.EventsOn('cmd:log', (logType: unknown, line: unknown) => {
    onLog(String(logType ?? ''), String(line ?? ''))
  })
  return () => {
    rt.EventsOff?.('cmd:log')
  }
}

export function isDesktop(): boolean {
  return typeof window !== 'undefined' && !!window.go?.main?.App
}

/**
 * Resolve the user's home directory via the backend so paths are absolute and
 * never rely on a literal "~" prefix. Returns '' when the Wails backend is not
 * present (plain browser mode).
 */
export async function getHomeDir(): Promise<string> {
  if (window.go?.main?.App?.HomeDir) {
    const home = await window.go.main.App.HomeDir()
    return (home || '').trim()
  }
  return ''
}

/** Check whether the local ll-builder tool is installed. */
export async function checkTool(): Promise<ToolStatus> {
  if (window.go?.main?.App?.CheckTool) {
    return window.go.main.App.CheckTool()
  }
  return {
    available: false,
    version: '',
    message: '当前为浏览器模式，未检测到 Wails 后端，无法调用 ll-builder。',
  }
}

/** 从后端获取模板列表（每个模板的 id + linglong.yaml 内容）。浏览器模式返回空列表。 */
export async function listTemplates(): Promise<TemplateInfo[]> {
  if (window.go?.main?.App?.ListTemplates) {
    return window.go.main.App.ListTemplates()
  }
  return []
}

/**
 * 把整个模板目录复制进 projectDir（项目目录）内，返回项目目录绝对路径。
 * 浏览器模式无法写磁盘，会抛错。
 */
export async function applyTemplateDir(templateId: string, projectDir: string): Promise<string> {
  if (window.go?.main?.App?.ApplyTemplate) {
    return window.go.main.App.ApplyTemplate(templateId, projectDir)
  }
  throw new Error('当前为浏览器模式，无法把模板目录复制到磁盘。')
}

/** 最近打开/创建的项目列表（按最近使用时间倒序）。浏览器模式返回空列表。 */
export async function listRecentProjects(): Promise<RecentProject[]> {
  if (window.go?.main?.App?.ListRecentProjects) {
    return window.go.main.App.ListRecentProjects()
  }
  return []
}

/** 在 projectDir 下创建 <name> 项目目录，返回其绝对路径；重名或非法名会抛错。 */
export async function createProject(projectDir: string, name: string): Promise<string> {
  if (window.go?.main?.App?.CreateProject) {
    return window.go.main.App.CreateProject(projectDir, name)
  }
  throw new Error('当前为浏览器模式，无法创建项目目录。')
}

/** 打开一个已存在的项目目录（校验目录内 linglong.yaml），返回绝对路径。 */
export async function openProject(dir: string): Promise<string> {
  if (window.go?.main?.App?.OpenProject) {
    return window.go.main.App.OpenProject(dir)
  }
  throw new Error('当前为浏览器模式，无法打开项目。')
}

/** 弹出系统目录选择器选择已有项目，返回绝对路径；取消时返回空字符串。 */
export async function openProjectDialog(): Promise<string> {
  if (window.go?.main?.App?.OpenProjectDialog) {
    return window.go.main.App.OpenProjectDialog()
  }
  throw new Error('当前为浏览器模式，无法弹出目录选择器。')
}

/** 弹出系统目录选择器选择任意目录（如新建项目的保存位置），返回绝对路径；取消时返回空字符串。 */
export async function chooseDirectory(): Promise<string> {
  if (window.go?.main?.App?.ChooseDirectory) {
    return window.go.main.App.ChooseDirectory()
  }
  throw new Error('当前为浏览器模式，无法弹出目录选择器。')
}

/** 读取项目目录中的 linglong.yaml 内容，供前端反向解析回表单。 */
export async function readProject(dir: string): Promise<string> {
  if (window.go?.main?.App?.ReadProject) {
    return window.go.main.App.ReadProject(dir)
  }
  throw new Error('当前为浏览器模式，无法读取项目文件。')
}

/** Save linglong.yaml into the given directory via the backend. */
export async function saveProject(dir: string, content: string): Promise<string> {
  if (window.go?.main?.App?.SaveProject) {
    return window.go.main.App.SaveProject(dir, content)
  }
  throw new Error('当前为浏览器模式，无法保存到本地磁盘。')
}

/** 把环境变量+前置命令合并出的 profile 内容写入项目目录；内容为空则删除已有 profile 文件。 */
export async function saveProfile(dir: string, profile: string): Promise<string> {
  if (window.go?.main?.App?.SaveProfile) {
    return window.go.main.App.SaveProfile(dir, profile)
  }
  throw new Error('当前为浏览器模式，无法写入 profile 文件。')
}

/** 用系统默认文件管理器打开项目目录（导出成功后调用）。 */
export async function openProjectDir(dir: string): Promise<string> {
  if (window.go?.main?.App?.OpenProjectDir) {
    return window.go.main.App.OpenProjectDir(dir)
  }
  throw new Error('当前为浏览器模式，无法打开本地目录。')
}

/** 构建 / 运行 / 导出前，确保项目目录里的 profile 文件与当前环境变量 / 前置命令一致。 */
async function syncProfile(dir: string, state: BuilderState): Promise<void> {
  const profile = profileContent(state)
  if (window.go?.main?.App?.SaveProfile) {
    await window.go.main.App.SaveProfile(dir, profile)
  }
}

/** Run `ll-builder build` on the generated linglong.yaml. debug 为 true 时注入调试环境变量。 */
export async function runBuild(dir: string, state: BuilderState, debug: boolean): Promise<string> {
  const yaml = generateYaml(state)
  if (window.go?.main?.App?.Build) {
    await syncProfile(dir, state)
    return window.go.main.App.Build(dir, yaml, debug)
  }
  // Browser fallback: simulate a build.
  return `[浏览器模式] 已生成 linglong.yaml（${yaml.length} 字节）。\n在桌面版中点击「构建」将调用本地 ll-builder build。`
}

/** Run `ll-builder run` to test the generated app. debug 为 true 时注入调试环境变量。 */
export async function runApp(dir: string, state: BuilderState, debug: boolean): Promise<string> {
  const yaml = generateYaml(state)
  if (window.go?.main?.App?.Run) {
    await syncProfile(dir, state)
    return window.go.main.App.Run(dir, yaml, debug)
  }
  // Browser fallback: simulate a run.
  return `[浏览器模式] 已生成 linglong.yaml（${yaml.length} 字节）。\n在桌面版中点击「测试运行」将调用本地 ll-builder run。`
}

/** Run `ll-builder export` on the generated linglong.yaml. debug 为 true 时注入调试环境变量。 */
export async function runExport(dir: string, state: BuilderState, debug: boolean): Promise<string> {
  const yaml = generateYaml(state)
  if (window.go?.main?.App?.Export) {
    await syncProfile(dir, state)
    return window.go.main.App.Export(dir, yaml, debug)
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