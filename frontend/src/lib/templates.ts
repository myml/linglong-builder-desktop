import { parse } from 'yaml'
import type { BuilderState, PackageKind, SourceItem } from './types'
import { blankState } from './types'

/**
 * 模板定义：一个模板 = 后端 templates/<id>/ 目录，目录内含 linglong.yaml 及
 * 模板自带的其它文件。前端只负责把该模板的 linglong.yaml 解析成：
 *   - UI 元信息：builder_ui.name（模板名）/ description（模板介绍）/ order（排序）
 *   - 表单初始值：package / base / runtime / sources / buildext / command /
 *     builder_ui.script（build/install 脚本原文）、builder_ui.env_vars / builder_ui.pre_exec
 */
export interface TemplateDef {
  id: string
  label: string
  description: string
  /** 排序权重，越小越靠前（来自 builder_ui.order，缺省 100）。 */
  order: number
  /** 模板原始 linglong.yaml 内容。 */
  yaml: string
  /** 从模板 linglong.yaml 解析出的表单选项。 */
  state: Partial<BuilderState>
}

/** 兜底：把任意 YAML 值转成字符串。 */
function str(v: unknown): string {
  if (v == null) return ''
  return String(v)
}

/** 字符串数组 → 以空格分隔的文本（apt 依赖等表单值）。 */
function listToText(v: unknown): string {
  if (!Array.isArray(v)) return ''
  return v.map(str).join(' ')
}

/** 只认表单支持的 4 种资源类型，未知类型回退为 git。 */
function parseSourceKind(v: unknown): SourceItem['kind'] {
  const k = str(v).toLowerCase()
  return k === 'git' || k === 'local' || k === 'archive' || k === 'file' ? k : 'git'
}

/** 只认表单支持的包类型，未知类型回退为 app。 */
function parseKind(v: unknown): PackageKind {
  return str(v).toLowerCase() === 'runtime' ? 'runtime' : 'app'
}

/**
 * 从 linglong.yaml 解析出表单选项。约定：
 * - build / install 脚本写在 builder_ui.script.build / builder_ui.script.install
 *   （本工具每次生成时写入的原文，无需拆分）；打开没有该字段的项目时，
 *   把顶层 build 字段整体作为 build，install 默认为空
 * - command 为启动命令（exec），多元素时以空格拼接；环境变量与前置命令
 *   分别写在 builder_ui.env_vars / builder_ui.pre_exec
 */
function parseConfig(doc: Record<string, any>): Partial<BuilderState> {
  const pkg = (doc.package ?? {}) as Record<string, any>
  const apt = (doc.buildext?.apt ?? {}) as Record<string, any>

  let buildScript = ''
  let installScript = ''
  const uiScript = ((doc.builder_ui as Record<string, any> | undefined)?.script ??
    {}) as Record<string, any>
  // script 对象存在即表示本工具写入过脚本（缺失的子字段视为空，例如只有 install 时 build 为空）；
  // 完全没有 script 的项目（手写/旧版）才回退到顶层 build 整体作为 build。
  if (Object.keys(uiScript).length > 0) {
    buildScript = typeof uiScript.build === 'string' ? uiScript.build.trim() : ''
    installScript = typeof uiScript.install === 'string' ? uiScript.install.trim() : ''
  } else if (typeof doc.build === 'string') {
    buildScript = doc.build.trim()
  }

  const command = Array.isArray(doc.command) ? doc.command.map(str) : []

  const sources: SourceItem[] = Array.isArray(doc.sources)
    ? doc.sources.map((s) => ({
        kind: parseSourceKind((s as { kind?: unknown })?.kind),
        url: str((s as { url?: unknown })?.url),
        commit: str((s as { commit?: unknown })?.commit),
        digest: str((s as { digest?: unknown })?.digest),
        name: str((s as { name?: unknown })?.name),
      }))
    : []

  return {
    id: str(pkg.id),
    name: str(pkg.name),
    version: str(pkg.version),
    description: str(pkg.description),
    kind: parseKind(pkg.kind),
    architecture: str(pkg.architecture),
    base: str(doc.base),
    runtime: str(doc.runtime),
    sources,
    aptBuildDepends: listToText(apt.build_depends),
    aptDepends: listToText(apt.depends),
    buildScript,
    installScript,
    exec: command.join(' '),
  }
}

/** 解析单个模板：builder_ui 元信息 + 表单选项。 */
export function parseTemplate(id: string, yamlText: string): TemplateDef {
  const doc = (parse(yamlText) ?? {}) as Record<string, any>
  const ui = (doc.builder_ui ?? {}) as Record<string, any>

  const state: Partial<BuilderState> = {
    ...parseConfig(doc),
    envVars: str(ui.env_vars),
    preExec: str(ui.pre_exec),
  }

  return {
    id,
    label: str(ui.name).trim() || id,
    description: str(ui.description).trim(),
    order: typeof ui.order === 'number' ? ui.order : 100,
    yaml: yamlText,
    state,
  }
}

/** 解析后端返回的模板列表，并按 order / id 排序。 */
export function parseTemplates(list: { id: string; yaml: string }[]): TemplateDef[] {
  return list
    .map((t) => parseTemplate(t.id, t.yaml))
    .sort((a, b) => a.order - b.order || a.id.localeCompare(b.id))
}

/**
 * 从「已生成的 linglong.yaml」反向读回表单（打开已有项目 / 最近项目）。
 * 与 parseTemplate 不同：command 只含 exec（多元素按空格拼接），
 * envVars / preExec 分别来自 builder_ui.env_vars / builder_ui.pre_exec
 * （生成时写入的扩展字段），template 记为 custom。
 */
export function parseProject(yamlText: string): BuilderState {
  const doc = (parse(yamlText) ?? {}) as Record<string, any>
  const ui = (doc.builder_ui ?? {}) as Record<string, any>
  return {
    ...blankState(),
    template: 'custom',
    ...parseConfig(doc),
    envVars: str(ui.env_vars),
    preExec: str(ui.pre_exec),
  }
}

/** 应用模板：解析该模板的 linglong.yaml 得到表单选项并覆盖到当前状态。 */
export function applyTemplate(def: TemplateDef, current: BuilderState): BuilderState {
  return { ...current, template: def.id, ...def.state }
}
