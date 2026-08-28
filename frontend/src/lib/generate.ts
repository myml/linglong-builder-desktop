import { stringify } from 'yaml'
import type { BuilderState } from './types'
import { splitList } from './types'

/**
 * build 与 install 拼接进同一条 build 脚本时使用的固定分隔注释。
 * 仅用于生成可读的 build 脚本；反向读回表单时不再依赖它拆分，
 * 而是读取 builder_ui.script 中的原始 build / install 内容。
 */
export const BUILD_INSTALL_SEPARATOR = '\n\n# ============ install ============\n\n'

/**
 * 自动追加到 build 末尾的 profile 安装段分隔注释。
 * 环境变量 / 前置命令非空时，会把该段接在 build（及 install）之后。
 */
export const PROFILE_SEPARATOR = '\n\n# ============ profile ============\n\n'

/** profile 安装段内容：把项目根目录的 profile 文件拷进容器 /etc，供启动时 source。 */
export const PROFILE_SCRIPT = 'mkdir $PREFIX/etc\ncp profile $PREFIX/etc/'

/**
 * 环境变量与前置命令合并成的 profile 文件内容：环境变量在前、前置命令在后。
 * 两者都为空时返回 ''，此时不生成 profile 段、也不写 profile 文件。
 */
export function profileContent(state: BuilderState): string {
  return [state.envVars.trim(), state.preExec.trim()].filter(Boolean).join('\n')
}

function sourceEntry(s: { kind: string; url: string; commit: string; digest: string; name: string }): Record<string, string> {
  const entry: Record<string, string> = { kind: s.kind }
  if (s.url.trim()) entry.url = s.url.trim()
  if (s.commit.trim()) entry.commit = s.commit.trim()
  if (s.digest.trim()) entry.digest = s.digest.trim()
  if (s.name.trim()) entry.name = s.name.trim()
  return entry
}

/** Build the full linglong YAML document object for a given state. */
export function buildLinglongConfig(state: BuilderState): Record<string, unknown> {
  const pkg: Record<string, unknown> = {
    id: state.id,
    name: state.name,
    version: state.version,
    description: state.description,
    kind: state.kind,
  }

  // architecture 由 ll-builder 根据宿主自动推断，不在 yaml 中输出

  const config: Record<string, unknown> = {
    version: '1',
    package: pkg,
  }

  if (state.base.trim()) config.base = state.base.trim()
  if (state.runtime.trim()) config.runtime = state.runtime.trim()

  const sources: Record<string, unknown>[] = []
  for (const s of state.sources) sources.push(sourceEntry(s))
  if (sources.length > 0) config.sources = sources

  const buildDepends = splitList(state.aptBuildDepends)
  const depends = splitList(state.aptDepends)
  if (buildDepends.length > 0 || depends.length > 0) {
    const apt: Record<string, unknown> = {}
    if (buildDepends.length > 0) apt.build_depends = buildDepends
    if (depends.length > 0) apt.depends = depends
    config.buildext = { apt }
  }

  // 顶层 build 字段每次运行时由表单动态生成：build + install 两部分合并
  // （install 追加到末尾，用 BUILD_INSTALL_SEPARATOR 分隔），环境变量或前置命令
  // 非空时再自动追加 profile 安装段（把项目里的 profile 拷进 /etc）。
  const buildParts = [state.buildScript.trim(), state.installScript.trim()].filter(Boolean)
  let build = buildParts.join(BUILD_INSTALL_SEPARATOR)
  if (profileContent(state)) {
    build = build
      ? `${build}${PROFILE_SEPARATOR}${PROFILE_SCRIPT}`
      : `${PROFILE_SEPARATOR.trimStart()}${PROFILE_SCRIPT}`
  }
  if (build.trim()) config.build = build

  // command 由 exec 按空白符分割成数组（首元素为可执行文件），符合 ll-builder 语义。
  // 启动环境变量与前置命令不混入 command，而是写入 builder_ui 扩展字段，
  // 保证从生成的 yaml 反向读回表单时可完整还原。
  const exec = state.exec.trim()
  config.command = exec ? exec.split(/\s+/) : ['']

  // builder_ui 是本工具专用的顶层扩展字段，承载桌面端表单需要往返的数据：
  //   script.build / script.install —— build 与 install 脚本原文（顶层 build 字段每次运行动态生成）；
  //   env_vars / pre_exec —— 环境变量与前置命令。
  // ll-builder 解析时忽略未知顶层键。
  const ui: Record<string, unknown> = {}
  const script: Record<string, unknown> = {}
  if (state.buildScript.trim()) script.build = state.buildScript
  if (state.installScript.trim()) script.install = state.installScript
  if (Object.keys(script).length > 0) ui.script = script
  if (state.envVars.trim()) ui.env_vars = state.envVars
  if (state.preExec.trim()) ui.pre_exec = state.preExec
  if (Object.keys(ui).length > 0) config.builder_ui = ui

  return config
}

/** Serialize a builder state to a linglong.yaml string. */
export function generateYaml(state: BuilderState): string {
  const doc = stringify(buildLinglongConfig(state), {
    lineWidth: 0,
    defaultStringType: 'PLAIN',
  })
  return `${doc.trim()}\n`
}