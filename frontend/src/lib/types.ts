// Linglong builder config model.

export type SourceKind = 'git' | 'file' | 'archive' | 'local'

/** 包类型：应用（app）或运行时（runtime）。 */
export type PackageKind = 'app' | 'runtime'

export interface SourceItem {
  kind: SourceKind
  url: string
  commit: string
  digest: string
  name: string
}

export interface BuilderState {
  // Step 1 — template
  template: string
  // Step 2 — basic info
  id: string
  name: string
  version: string
  description: string
  // architecture 由 ll-builder 推断，无需用户设置
  kind: PackageKind
  architecture: string
  // Step 3 — build environment
  base: string
  runtime: string
  // Step 4 — build (source & build)
  sources: SourceItem[]
  aptBuildDepends: string // whitespace separated
  aptDepends: string
  buildScript: string
  installScript: string
  // Step 5 — export / launch
  envVars: string // one KEY=VALUE per line
  preExec: string // one command per line
  exec: string
}

/**
 * 结构性空白状态：不含任何模板内容，仅提供字段兜底。
 * 默认值由「空模板」的 linglong.yaml（templates/empty/linglong.yaml）
 * 解析而来，见 @/lib/templates 的 applyTemplate / parseTemplates。
 */
export function blankState(): BuilderState {
  return {
    template: 'empty',
    id: '',
    name: '',
    version: '',
    description: '',
    kind: 'app',
    architecture: '',
    base: '',
    runtime: '',
    sources: [],
    aptBuildDepends: '',
    aptDepends: '',
    buildScript: '',
    installScript: '',
    envVars: '',
    preExec: '',
    exec: '',
  }
}

/** Convert raw text ("pkg-a pkg-b\nalpha") into a trimmed unique list. */
export function splitList(text: string): string[] {
  return Array.from(
    new Set(
      text
        .split(/[\s,]+/)
        .map((s) => s.trim())
        .filter(Boolean),
    ),
  )
}

/** Non-empty shell command lines → array. */
export function parseCommands(text: string): string[] {
  return text
    .split(/\r?\n/)
    .map((l) => l.trim())
    .filter(Boolean)
}