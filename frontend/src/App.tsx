import { useCallback, useEffect, useRef, useState } from 'react'
import {
  Bot,
  ChevronLeft,
  ChevronRight,
  FolderOpen,
  Home,
  Package,
} from 'lucide-react'

import { Button } from '@/components/ui/button'
import { Separator } from '@/components/ui/separator'
import { StepIndicator, STEPS } from '@/components/Stepper'
import { StepHome } from '@/components/StepHome'
import { StepCreate } from '@/components/StepCreate'
import { StepImport } from '@/components/StepImport'
import { StepBasic } from '@/components/StepBasic'
import { StepBuildEnv } from '@/components/StepBuildEnv'
import { StepSource } from '@/components/StepSource'
import { StepExport } from '@/components/StepExport'
import { AiPanel } from '@/components/AiPanel'
import { AiChatSidebar } from '@/components/AiChatSidebar'
import { DirectoryPicker } from '@/components/DirectoryPicker'
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from '@/components/ui/tooltip'
import { applyTemplate, parseProject, parseTemplates } from '@/lib/templates'
import type { TemplateDef } from '@/lib/templates'
import { generateYaml, profileContent } from '@/lib/generate'
import { blankState } from '@/lib/types'
import type { BuilderState } from '@/lib/types'
import {
  applyTemplateDir,
  checkTool,
  chooseDirectory,
  createProject,
  getHomeDir,
  appVersion as getAppVersion,
  hasWailsBackend,
  importProject,
  listRecentProjects,
  listTemplates,
  openProject,
  openProjectDialog,
  openProjectDir,
  readProject,
  revealProjectFile,
  runtimeMode,
  runApp,
  runBuild,
  runExport,
  saveProfile,
  saveProject,
  subscribeAIConfig,
  subscribeAITool,
  subscribeAIToolStart,
  subscribeCommandLog,
  subscribeRunExit,
  stopRun,
} from '@/lib/backend'
import type { RecentProject } from '@/lib/backend'

// 兜底默认目录：桌面版启动后会用后端返回的真实家目录覆盖为绝对路径，
// 避免出现无法被识别的字面 "~"。
const DEFAULT_DIR = '~/linglong-projects'

/** 剥离 ANSI 转义序列并把 \r 规范为换行，避免终端控制码在日志里显示成乱码。 */
function sanitizeAnsi(text: string): string {
  return text
    .replace(/\x1b\[[0-9;?]*[ -/]*[@-~]/g, '')
    .replace(/\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)/g, '')
    .replace(/\r\n/g, '\n')
    .replace(/\r/g, '\n')
}

/**
 * 判断状态里是否带有「入门视图」隐藏的高级字段值。有则应在打开项目 / 选用模板
 * 时自动切换到高级视图，避免已有配置被藏起来看不到。
 * 隐藏字段：sources、aptBuildDepends / aptDepends、envVars / preExec、kind ≠ app。
 */
function hasAdvancedValues(s: BuilderState): boolean {
  return (
    s.kind !== 'app' ||
    s.sources.length > 0 ||
    s.aptBuildDepends.trim() !== '' ||
    s.aptDepends.trim() !== '' ||
    s.envVars.trim() !== '' ||
    s.preExec.trim() !== ''
  )
}

/** 顶部「AI 修改了：…」提示里的一个字段链接：点击跳到对应向导步骤并高亮表单控件。 */
interface NoticeLink {
  label: string
  step: number
  stateKey: string
}

/** 顶部提示：text 为文案；links 存在时在文案后渲染可点击的字段名。 */
interface NoticeState {
  text: string
  key: number
  links?: NoticeLink[]
}

/** 只在高级视图显示的表单字段：点击提示里的链接时先切到高级视图再定位。 */
const ADVANCED_ONLY_FIELDS = new Set([
  'kind',
  'sources',
  'aptBuildDepends',
  'aptDepends',
  'envVars',
  'preExec',
])

export default function App() {
  // 模板由后端从 templates/ 目录读取；浏览器模式为空列表。
  const [templates, setTemplates] = useState<TemplateDef[]>([])
  const [state, setState] = useState<BuilderState>(() => blankState())
  const [step, setStep] = useState(0)
  const [building, setBuilding] = useState(false)
  const [exporting, setExporting] = useState(false)
  const [running, setRunning] = useState(false)
  // 是否已成功执行过一次「测试运行」：默认 false，导出按钮因此禁用，
  // 成功运行一次后解锁，防止未验证的包被直接导出。
  const [runOnce, setRunOnce] = useState(false)
  const [buildLog, setBuildLog] = useState<string[]>([])
  const [exportLog, setExportLog] = useState<string[]>([])
  // 记录上次已部署（build）的 profile 内容；环境变量/前置命令变更后，
  // 点「测试运行」会先自动执行一次 build 部署，再运行应用。
  const deployedProfile = useRef<string | null>(null)
  const [debugLog, setDebugLog] = useState(false)
  const [errors, setErrors] = useState<Record<string, string>>({})
  const [toolStatus, setToolStatus] = useState({ available: false, version: '', message: '检查中…' })
  const [version, setVersion] = useState('')
  // 视图：home=首页，create=新建项目（选择模板 + 项目名），import=导入项目（Git 地址），wizard=分步向导，ai=AI 服务设置页。
  const [view, setView] = useState<'home' | 'create' | 'import' | 'wizard' | 'ai'>('home')
  // 从哪个视图进入 AI 页：返回按钮恢复原视图（向导或首页）。
  const aiReturnView = useRef<'home' | 'wizard'>('home')
  // 高级 / 入门：默认入门视图，隐藏 APT 依赖、环境变量、前置命令等高级功能。
  const [advanced, setAdvanced] = useState(false)
  const [recent, setRecent] = useState<RecentProject[]>([])
  // 项目根目录（新建项目创建在这里）；项目目录指向当前实际项目文件夹。
  const [projectRoot, setProjectRoot] = useState(DEFAULT_DIR)
  const [projectDir, setProjectDir] = useState(DEFAULT_DIR)
  // 右侧 AI 对话栏：打开项目后自动出现，可手动收起。
  const [aiSidebarOpen, setAiSidebarOpen] = useState(true)
  // AI 正在执行的构建/导出工具（空串表示不是 AI 触发的运行）。
  // 界面据此自动切到对应步骤，并把 cmd:log 的实时输出写进对应日志区。
  const aiTool = useRef<'' | 'build' | 'export' | 'run'>('')
  // 本轮对话里 AI 触发的构建/导出次数 + 最近一次开始时间（用于日志标记与耗时）。
  const aiBuildCount = useRef(0)
  const aiExportCount = useRef(0)
  const aiRunCount = useRef(0)
  const aiRunStarted = useRef(0)
  const projectDirRef = useRef(projectDir)
  projectDirRef.current = projectDir
  // 版本号来自后端 RuntimeInfo（desktop/server 都可用），浏览器模式为空。
  useEffect(() => {
    void getAppVersion().then(setVersion)
  }, [])
  // 磁盘上 linglong.yaml 当前内容的快照：表单改动后 400ms 防抖自动写盘，返回首页 /
  // 发消息给 AI 前也会兜底写一次。用它判断表单与磁盘是否一致，避免重复写盘，也避免
  // AI 按旧磁盘内容覆盖用户编辑、或用户之后的保存把 AI 的修改覆盖回去。
  // 更新时机：读到项目、build/export/run 成功、重新读盘、自动保存成功。
  const savedYamlRef = useRef('')
  // 表单是否有用户改动：只有真正编辑过才自动写盘，避免打开项目 / 被 AI 刷新时
  // 把「解析后再生成」的规范化 yaml 立刻写回磁盘（会丢注释与表单不支持的字段）。
  const formDirtyRef = useRef(false)
  // 最近一次自动保存失败的原因：连续输入时同一个错误只提示一次，避免刷屏。
  const lastSaveErrorRef = useRef('')
  // 最近一次 ai:config 的提示（文案 + 可点击字段链接）：本轮结束时 onProjectChanged
  // 还会再读一次盘，沿用它避免把更具体的提示覆盖成通用文案。
  const aiConfigNoticeRef = useRef<{ text: string; links?: NoticeLink[] } | null>(null)

  // AI 调用 build / export / run 工具时，界面自动跳到对应步骤并同步日志与按钮状态：
  // - ai:tool:start：build 切「构建」、export/run 切「导出」，按钮进入运行中状态，
  //   日志区写下「第 N 次开始」；
  // - cmd:log：AI 期间把输出实时追加到对应日志区（用户自己点的运行由各自 handler
  //   订阅，这里只在 AI 驱动时接管，避免日志重复）；
  // - ai:tool（结束）：build/export 复位按钮并写「第 N 次结束：成功（耗时）」；
  //   run 终止后进程仍在跑，所以保持「运行中」，等 run:exit 事件再复位；
  // - run:exit：应用真正退出（用户关窗口或被 stop）时复位「运行中」；
  // - 一轮对话结束（onTurnEnd）：兜底复位，避免中断/报错时状态卡住。
  useEffect(() => {
    // 日志标记里的结论可能很长（如 run 的说明），截断显示，完整内容在对话里。
    const short = (text: string, max = 42) => (text.length > max ? text.slice(0, max) + '…' : text)
    const labelOf = (name: string) => (name === 'build' ? '构建' : name === 'run' ? '试运行' : '导出')
    const countOf = (name: string) =>
      name === 'build' ? aiBuildCount : name === 'run' ? aiRunCount : aiExportCount

    const finishRun = (name: string, summary: string) => {
      if (aiTool.current !== name) return
      aiTool.current = ''
      const secs = ((Date.now() - aiRunStarted.current) / 1000).toFixed(1)
      const mark = `[AI] ── 第 ${countOf(name).current} 次${labelOf(name)}结束：${short(summary)}（${secs}s）──`
      if (name === 'build') {
        setBuilding(false)
        setBuildLog((prev) => [...prev, mark])
      } else if (name === 'run') {
        // 试运行还在跑就保持「运行中」，由 run:exit 复位；已退出则立即复位。
        if (/正常退出|异常退出|已被停止|启动失败/.test(summary)) setRunning(false)
        if (/启动成功/.test(summary)) setRunOnce(true)
        setExportLog((prev) => [...prev, mark])
      } else {
        setExporting(false)
        setExportLog((prev) => [...prev, mark])
      }
    }

    const offStart = subscribeAIToolStart((_session, name) => {
      if (name !== 'build' && name !== 'export' && name !== 'run') return
      if (!projectDirRef.current.trim()) return
      aiTool.current = name
      countOf(name).current += 1
      aiRunStarted.current = Date.now()
      setView('wizard')
      setStep(name === 'build' ? 2 : 3)
      const mark = `[AI] ── 第 ${countOf(name).current} 次${labelOf(name)}开始 ──`
      if (name === 'build') {
        setBuilding(true)
        setBuildLog((prev) => [...prev, mark])
      } else if (name === 'run') {
        setRunning(true)
        setExportLog((prev) => [...prev, mark])
      } else {
        setExporting(true)
        setExportLog((prev) => [...prev, mark])
      }
    })
    const offDone = subscribeAITool((_session, name, summary) => {
      // stop 工具：直接把运行态复位。
      if (name === 'stop') {
        setRunning(false)
        setExportLog((prev) => [...prev, `[AI] ── ${summary || '已停止运行'} ──`])
        return
      }
      finishRun(name, summary)
    })
    const offLog = subscribeCommandLog((logType, line) => {
      if (!aiTool.current) return
      if (logType === 'build') setBuildLog((prev) => [...prev, line])
      else setExportLog((prev) => [...prev, line])
    })
    // 试运行退出（用户关窗口或被 stop）：复位「运行中」。
    const offRunExit = subscribeRunExit((code, message) => {
      setRunning(false)
      const line =
        message === '已停止'
          ? '[AI] ── 应用已被停止 ──'
          : `[AI] ── 应用已退出（退出码 ${code}）──`
      setExportLog((prev) => [...prev, line])
    })
    return () => {
      offStart()
      offDone()
      offLog()
      offRunExit()
    }
  }, [])

  // 对话结束（成功/失败/中断）时兜底复位：AI 触发的构建/导出若还挂着运行态，
  // 说明这一轮异常结束了，把界面恢复成可操作状态。
  const resetAIRun = useCallback(() => {
    aiBuildCount.current = 0
    aiExportCount.current = 0
    aiRunCount.current = 0
    const name = aiTool.current
    aiTool.current = ''
    if (name === 'build') {
      setBuilding(false)
      setBuildLog((prev) => [...prev, '[AI] ── 构建已结束（本轮对话结束）──'])
    } else if (name === 'export') {
      setExporting(false)
      setExportLog((prev) => [...prev, '[AI] ── 导出已结束（本轮对话结束）──'])
    }
    // 试运行本来就会跨轮次继续跑，这里不复位 running。
  }, [])

  // 打开项目（项目目录变化）后自动展开右侧 AI 对话栏。
  useEffect(() => {
    if (projectDir.trim() !== '') setAiSidebarOpen(true)
  }, [projectDir])
  // 服务端模式的目录浏览弹窗：project=打开已有项目，root=选择新建项目保存位置。
  const [picker, setPicker] = useState<'project' | 'root' | null>(null)
  // 全局提示（如打开非有效项目目录失败），显示在页面顶部；以时间戳为 key 触发重复提示。
  const [notice, setNotice] = useState<NoticeState | null>(null)

  // 用后端返回的真实家目录拼出绝对路径，替代字面 "~/"。
  useEffect(() => {
    getHomeDir().then((home) => {
      if (home) {
        const root = `${home.replace(/\/+$/, '')}/linglong-projects`
        setProjectRoot(root)
        setProjectDir(root)
      }
    })
  }, [])

  // 从后端加载模板列表；加载完成后默认应用「空模板」的表单默认值。
  useEffect(() => {
    listTemplates()
      .then((list) => {
        const defs = parseTemplates(list)
        setTemplates(defs)
        const initial = defs.find((d) => d.id === 'empty') ?? defs[0]
        if (initial) setState((s) => applyTemplate(initial, s))
      })
      .catch(() => setTemplates([]))
  }, [])

  // 加载最近项目列表（首页展示；浏览器模式为空列表）。
  useEffect(() => {
    listRecentProjects().then(setRecent).catch(() => setRecent([]))
  }, [])

  useEffect(() => {
    checkTool().then((s) => {
      setToolStatus(s)
      if (!s.available) {
        setBuildLog((prev) =>
          prev.length ? prev : [`[提示] ${s.message}`],
        )
      }
    })
  }, [])

  // 环境变量 / 前置命令变动时（或选择模板、打开项目填充时），自动把两者合并
  // 成项目目录里的 profile 文件（环境变量在前、前置命令在后），供 build 的 profile 段拷贝。
  useEffect(() => {
    if (view !== 'wizard' || !hasWailsBackend()) return
    const profile = profileContent(state)
    const t = setTimeout(() => {
      saveProfile(projectDir, profile).catch(() => {})
    }, 400)
    return () => clearTimeout(t)
  }, [state.envVars, state.preExec, view, projectDir])

  const patch = useCallback((p: Partial<BuilderState>) => {
    // 标记为「用户改动」：只有改动过的表单才参与自动写盘。
    formDirtyRef.current = true
    setState((s) => ({ ...s, ...p }))
  }, [])

  /** 把表单当前内容写入项目目录的 linglong.yaml；与磁盘快照一致时不写。返回是否真的写盘。 */
  const persistForm = useCallback(async (): Promise<boolean> => {
    const dir = projectDir.trim()
    if (!dir) return false
    const yaml = generateYaml(state)
    if (yaml === savedYamlRef.current) {
      formDirtyRef.current = false
      return false
    }
    await saveProject(dir, yaml)
    savedYamlRef.current = yaml
    formDirtyRef.current = false
    lastSaveErrorRef.current = ''
    return true
  }, [projectDir, state])

  // 表单改动后 400ms 防抖自动保存 linglong.yaml（与 profile 的保存节奏一致）：
  // 不再等到构建 / 导出 / 试运行才落盘；点「首页」时还会再兜底同步一次。
  // 只保存用户真正改过的表单：打开项目或被 AI 刷新时 formDirtyRef 为 false，不重写磁盘。
  useEffect(() => {
    if (!hasWailsBackend() || !projectDir.trim() || !formDirtyRef.current) return
    const t = setTimeout(() => {
      persistForm().catch((e) => {
        const reason = e instanceof Error ? e.message : String(e)
        if (lastSaveErrorRef.current === reason) return
        lastSaveErrorRef.current = reason
        setNotice({ text: `自动保存 linglong.yaml 失败：${reason}`, key: Date.now() })
      })
    }, 400)
    return () => clearTimeout(t)
  }, [persistForm, projectDir])

  const validate = (s: number): boolean => {
    const errs: Record<string, string> = {}
    if (s === 0) {
      if (!state.name.trim()) errs.name = '请输入应用名称'
      if (!state.id.trim()) errs.id = '请输入唯一 ID'
      if (!state.version.trim()) errs.version = '请输入版本号'
    }
    if (s === 1) {
      if (!state.base.trim()) errs.base = '请输入 base 基础环境'
      // runtime 非必填：不填时生成的 yaml 不含 runtime 字段。
    }
    if (s === 2) {
      for (let i = 0; i < state.sources.length; i++) {
        if (!state.sources[i].url.trim()) errs[`source-${i}`] = `资源 ${i + 1} 的 URL 不能为空`
      }
    }
    setErrors(errs)
    return Object.keys(errs).length === 0
  }

  const next = () => {
    if (!validate(step)) return
    if (step < STEPS.length - 1) setStep(step + 1)
  }
  const back = () => {
    if (step > 0) setStep(step - 1)
  }

  const doBuild = async () => {
    if (!validate(2)) return
    setBuilding(true)
    setBuildLog([
      `[linglong-builder] 正在校验项目配置…`,
      `  包：${state.name} (${state.id}) @ ${state.version}`,
      `  基础环境: ${state.base || '-'}  运行时: ${state.runtime || '-'}`,
      `  资源: ${state.sources.length} 项`,
      `  脚本: ${state.buildScript ? '已配置' : '未配置'}`,
      `  工作目录: ${projectDir}`,
      `  调试模式: ${debugLog ? '开启' : '关闭'}`,
    ])
    // 订阅后端实时日志：命令每输出一行立即追加，而不是等命令结束后一次性显示。
    let received = 0
    const unsubscribe = subscribeCommandLog((logType, line) => {
      if (logType !== 'build') return
      received++
      setBuildLog((prev) => [...prev, line])
    })
    try {
      const out = await runBuild(projectDir, state, debugLog)
      // runBuild 会把这份 generateYaml(state) 写入项目目录：记录磁盘当前内容。
      savedYamlRef.current = generateYaml(state)
      formDirtyRef.current = false
      deployedProfile.current = profileContent(state)
      setBuildLog((prev) => [
        ...prev,
        '[ll-builder] 构建完成。',
        // 兜底：若事件未生效（如浏览器模式），补上完整输出避免丢日志。
        ...(received === 0 ? [sanitizeAnsi(out).trim() || '（无输出）'] : []),
      ])
    } catch (e) {
      setBuildLog((prev) => [
        ...prev,
        `[ll-builder] 构建失败：${e instanceof Error ? e.message : String(e)}`,
      ])
    } finally {
      unsubscribe()
      setBuilding(false)
    }
  }

  const doStopRun = async () => {
    try {
      await stopRun()
    } finally {
      setRunning(false)
    }
  }

  const doTestRun = async () => {
    setRunning(true)
    setExportLog((prev) => [
      ...prev,
      `[linglong-builder] 正在调用 ll-builder run…`,
      `  工作目录: ${projectDir}`,
      `  调试模式: ${debugLog ? '开启' : '关闭'}`,
    ])
    // 运行阶段（含自动部署 build）的输出实时追加到导出输出区。
    let received = 0
    const unsubscribe = subscribeCommandLog((_logType, line) => {
      received++
      setExportLog((prev) => [...prev, line])
    })
    try {
      // 环境变量 / 前置命令（profile 内容）自上次部署后有变更时，
      // 先自动执行一次 ll-builder build 部署新 profile，再运行应用。
      const currentProfile = profileContent(state)
      if (currentProfile !== deployedProfile.current) {
        setExportLog((prev) => [
          ...prev,
          '[linglong-builder] 检测到环境变量 / 前置命令有变更，先执行 ll-builder build 部署…',
        ])
        try {
          await runBuild(projectDir, state, debugLog)
          savedYamlRef.current = generateYaml(state)
          formDirtyRef.current = false
          deployedProfile.current = currentProfile
          setExportLog((prev) => [
            ...prev,
            '[ll-builder] build 完成，新 profile 已部署。',
          ])
        } catch (be) {
          setExportLog((prev) => [
            ...prev,
            `[ll-builder] 构建失败，已中止测试运行：${be instanceof Error ? be.message : String(be)}`,
          ])
          return
        }
      }
      const out = await runApp(projectDir, state, debugLog)
      savedYamlRef.current = generateYaml(state)
      formDirtyRef.current = false
      setRunOnce(true)
      setExportLog((prev) => [
        ...prev,
        '[ll-builder] 运行完成，无报错。',
        // 兜底：若事件未生效（如浏览器模式），补上完整输出避免丢日志。
        ...(received === 0 ? [sanitizeAnsi(out).trim() || '（无输出）'] : []),
      ])
    } catch (e) {
      setExportLog((prev) => [
        ...prev,
        `[ll-builder] 运行出错：${e instanceof Error ? e.message : String(e)}`,
      ])
    } finally {
      unsubscribe()
      setRunning(false)
    }
  }

  const doExport = async () => {
    setExporting(true)
    setExportLog((prev) => [
      ...prev,
      `[linglong-builder] 正在调用 ll-builder export…`,
      `  工作目录: ${projectDir}`,
      `  调试模式: ${debugLog ? '开启' : '关闭'}`,
    ])
    let received = 0
    const unsubscribe = subscribeCommandLog((logType, line) => {
      if (logType !== 'export') return
      received++
      setExportLog((prev) => [...prev, line])
    })
    try {
      const out = await runExport(projectDir, state, debugLog)
      // runExport 同样会把这份 generateYaml(state) 写入项目目录。
      savedYamlRef.current = generateYaml(state)
      formDirtyRef.current = false
      setExportLog((prev) => [
        ...prev,
        '[ll-builder] 导出调用完成。',
        // 兜底：若事件未生效（如浏览器模式），补上完整输出避免丢日志。
        ...(received === 0 ? [sanitizeAnsi(out).trim() || '（无输出）'] : []),
      ])
      // 导出成功后直接用系统文件管理器打开项目目录
      try {
        const dir = await openProjectDir(projectDir)
        setExportLog((prev) => [...prev, `[linglong-builder] 已打开项目目录：${dir}`])
      } catch (oe) {
        setExportLog((prev) => [
          ...prev,
          `[linglong-builder] 打开项目目录失败：${oe instanceof Error ? oe.message : String(oe)}`,
        ])
      }
    } catch (e) {
      setExportLog((prev) => [
        ...prev,
        `[ll-builder] 导出失败：${e instanceof Error ? e.message : String(e)}`,
      ])
    } finally {
      unsubscribe()
      setExporting(false)
    }
  }

  const refreshRecent = useCallback(() => {
    listRecentProjects().then(setRecent).catch(() => setRecent([]))
  }, [])

  /** 把已有项目读入向导：反向解析 linglong.yaml，直接进入基础信息步骤（向导不含模板选择）。 */
  const openProjectIntoWizard = async (dir: string) => {
    try {
      const yaml = await readProject(dir)
      savedYamlRef.current = yaml
      formDirtyRef.current = false
      const next = parseProject(yaml)
      setState(next)
      // 项目自带入门视图隐藏的高级字段时，自动切到高级视图，避免配置被藏起来。
      if (hasAdvancedValues(next)) setAdvanced(true)
      setProjectDir(dir)
      setStep(0)
      setErrors({})
      setBuildLog([])
      setExportLog([])
      setRunOnce(false)
      deployedProfile.current = null
      setView('wizard')
      refreshRecent()
    } catch (e) {
      // 目录里没有 linglong.yaml（或后端读取失败）：给出明确提示，避免静默失败。
      setNotice({ text: `打开项目失败：${e instanceof Error ? e.message : String(e)}`, key: Date.now() })
    }
  }

  /**
   * AI 改过项目文件后：重新读取 linglong.yaml 刷新表单（保持当前步骤与日志）。
   * notice 用于替换默认的顶部提示（如 ai:config 带来的「AI 修改了：…」+ 字段链接）。
   */
  const reloadProjectFromDisk = useCallback(
    async (notice?: { text: string; links?: NoticeLink[] }) => {
    const dir = projectDir.trim()
    if (!dir) return
    try {
      const yaml = await readProject(dir)
      // 磁盘内容变了：同步快照，避免下一次发消息前把它当成「未保存修改」再写一遍。
      savedYamlRef.current = yaml
      formDirtyRef.current = false
      const next = parseProject(yaml)
      setState(next)
      if (hasAdvancedValues(next)) setAdvanced(true)
      setNotice({
        ...(notice ?? { text: 'AI 已修改项目文件，表单已同步刷新' }),
        key: Date.now(),
      })
    } catch (e) {
      setNotice({
        text: `重新读取项目失败：${e instanceof Error ? e.message : String(e)}`,
        key: Date.now(),
      })
    }
    },
    [projectDir],
  )

  /**
   * 点击顶部「AI 修改了：…」提示里的字段链接：切到该字段所在步骤（必要时展开高级视图），
   * 滚动到对应控件并短暂高亮+聚焦。控件由各步骤组件用 data-field=<stateKey> 标注。
   */
  const jumpToField = useCallback((link: NoticeLink) => {
    if (ADVANCED_ONLY_FIELDS.has(link.stateKey)) setAdvanced(true)
    setView('wizard')
    setStep(link.step)
    // 等步骤切换 / 高级视图展开渲染完成后再定位控件。
    window.setTimeout(() => {
      const el = document.querySelector<HTMLElement>(`[data-field="${link.stateKey}"]`)
      if (!el) return
      el.scrollIntoView({ block: 'center', behavior: 'smooth' })
      if (el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement) {
        el.focus({ preventScroll: true })
      }
      el.classList.add('ai-field-highlight')
      window.setTimeout(() => el.classList.remove('ai-field-highlight'), 2000)
    }, 180)
  }, [])

  /**
   * 发消息给 AI 之前调用：表单与磁盘（savedYamlRef）不一致时先把表单内容写盘，
   * 返回要作为本轮 system 通知传给后端的文本（一致/未打开项目时返回空串）。
   * 写盘成功 → 告知模型磁盘已与表单一致；失败 → 提醒模型先 read_file 再改。
   */
  const beforeAISend = useCallback(async (): Promise<string> => {
    if (!projectDir.trim()) return ''
    try {
      const wrote = await persistForm()
      if (!wrote) return ''
      return '系统通知：本轮开始前，前端已把表单当前内容写入项目目录的 linglong.yaml（磁盘与表单一致）；修改文件时请以磁盘内容为准。'
    } catch (e) {
      const reason = e instanceof Error ? e.message : String(e)
      return `系统通知：表单自动保存失败（${reason}），磁盘内容可能落后于表单；修改 linglong.yaml 前请先 read_file 确认。`
    }
  }, [projectDir, persistForm])

  // 后端写 linglong.yaml 时做了门禁校验：通过后推 ai:config（字段级变动 + 所在步骤），
  // 前端据此跳到对应步骤、提示「AI 修改了：…」并重新读盘刷新表单（reload 内同步快照）。
  useEffect(() => {
    const off = subscribeAIConfig((_session, changes) => {
      if (!projectDirRef.current.trim()) return
      setView('wizard')
      let notice: { text: string; links?: NoticeLink[] } | undefined
      if (changes.length > 0) {
        // changes 的 step 从 0 开始（0 基础信息、1 构建环境、2 构建、3 导出）。
        setStep(Math.min(...changes.map((c) => c.step)))
        const seen = new Set<string>()
        const links: NoticeLink[] = []
        for (const c of changes) {
          const label = c.label.trim()
          if (!label || !c.stateKey) continue
          const dedupe = `${label}|${c.step}|${c.stateKey}`
          if (seen.has(dedupe)) continue
          seen.add(dedupe)
          links.push({ label, step: c.step, stateKey: c.stateKey })
        }
        if (links.length > 0) {
          // 文案只保留前缀，字段名渲染成可点击链接（点击跳步骤并高亮控件）。
          notice = { text: 'AI 修改了：', links }
          aiConfigNoticeRef.current = notice
        }
      }
      void reloadProjectFromDisk(notice)
    })
    return off
  }, [reloadProjectFromDisk])

  /** 首页：新建项目 → 跳转到新建页（选择模板 + 项目名），创建后进入向导。 */
  const handleCreateNew = () => {
    setErrors({})
    setBuildLog([])
    setExportLog([])
    setView('create')
  }

  /** 首页：导入项目 → 跳转到导入页（输入 Git 地址），克隆后进入向导。 */
  const handleImportNew = () => {
    setErrors({})
    setBuildLog([])
    setExportLog([])
    setView('import')
  }

  /** 新建页：更改项目保存位置（根目录）。桌面版弹系统对话框，服务端模式用目录浏览弹窗，取消时保持不变。 */
  const handleChangeRoot = async () => {
    if ((await runtimeMode()) === 'server') {
      setPicker('root')
      return
    }
    const dir = await chooseDirectory()
    if (dir) setProjectRoot(dir)
  }

  /** 新建页：校验项目名、创建目录并复制所选模板，随后进入向导（基础信息步骤）。 */
  const handleCreate = async (name: string, templateId: string) => {
    const dir = await createProject(projectRoot, name)
    // 只有「新建项目」才把整个模板目录复制进项目目录（打开已有项目不复制，避免覆盖）。
    let target = dir
    if (hasWailsBackend() && templateId) {
      target = await applyTemplateDir(templateId, dir)
    }
    const def = templates.find((x) => x.id === templateId)
    const next = def ? applyTemplate(def, blankState()) : blankState()
    setState(next)
    // 所选模板自带高级字段时自动切到高级视图，避免这些配置被隐藏。
    if (hasAdvancedValues(next)) setAdvanced(true)
    setProjectDir(target)
    setStep(0)
    setErrors({})
    setBuildLog([])
    setExportLog([])
    setRunOnce(false)
    deployedProfile.current = null
    // 新项目目录里的 linglong.yaml 是模板复制过来的，与表单未必一致：
    // 快照清空，保证发消息给 AI 前一定会先按表单写一次盘。
    savedYamlRef.current = ''
    formDirtyRef.current = false
    setView('wizard')
    refreshRecent()
  }

  /** 导入页：git clone 到保存位置下的 name 子目录（name 留空则自动取地址最后一段），读取（或补上的空模板）linglong.yaml 进入向导。 */
  const handleImport = async (gitUrl: string, name: string) => {
    const dir = await importProject(projectRoot, gitUrl, name)
    // 克隆后仓库可能自带 linglong.yaml；缺省时后端已补空模板，此处统一读取解析。
    let next: BuilderState
    let diskYaml = ''
    try {
      const yaml = await readProject(dir)
      diskYaml = yaml
      next = parseProject(yaml)
    } catch {
      next = blankState()
    }
    savedYamlRef.current = diskYaml
    formDirtyRef.current = false
    setState(next)
    if (hasAdvancedValues(next)) setAdvanced(true)
    setProjectDir(dir)
    setStep(0)
    setErrors({})
    setBuildLog([])
    setExportLog([])
    setRunOnce(false)
    deployedProfile.current = null
    setView('wizard')
    refreshRecent()
  }

  /** 首页：打开现有项目。桌面版弹系统对话框，服务端模式用目录浏览弹窗。 */
  const handleOpenExisting = async () => {
    if ((await runtimeMode()) === 'server') {
      setPicker('project')
      return
    }
    const dir = await openProjectDialog()
    if (dir) await openProjectIntoWizard(dir)
  }

  /** 首页：打开最近项目。 */
  const handleOpenRecent = async (dir: string) => {
    const d = await openProject(dir)
    await openProjectIntoWizard(d)
  }

  /**
   * 返回首页（保留当前项目目录与表单）：先把未保存的表单写盘（yaml + profile），
   * 避免 400ms 防抖还没触发时用户离开向导导致编辑丢失；
   * 写盘失败只提示，不阻塞返回（表单内容仍留在内存）。
   */
  const goHome = async () => {
    if (hasWailsBackend() && projectDir.trim()) {
      try {
        await persistForm()
        await saveProfile(projectDir, profileContent(state))
      } catch (e) {
        const reason = e instanceof Error ? e.message : String(e)
        setNotice({ text: `保存项目文件失败：${reason}`, key: Date.now() })
      }
    }
    setView('home')
    setStep(0)
    refreshRecent()
  }

  /** 打开 AI 服务设置（侧边栏齿轮入口）。 */
  const openAISettings = () => {
    aiReturnView.current = view === 'wizard' ? 'wizard' : 'home'
    setView('ai')
  }

  /** 从 AI 页返回之前的视图。 */
  const backFromAI = () => {
    setView(aiReturnView.current)
  }

  /** 用系统默认文件管理器打开项目目录，并默认选中 linglong.yaml。 */
  const openInFileManager = async () => {
    const dir = projectDir.trim()
    if (!dir) {
      setNotice({ text: '还没有打开项目目录，无法打开文件管理器。', key: Date.now() })
      return
    }
    try {
      await revealProjectFile(dir)
    } catch (e) {
      setNotice({
        text: `打开文件管理器失败：${e instanceof Error ? e.message : String(e)}`,
        key: Date.now(),
      })
    }
  }

  return (
    <div
      className={`mx-auto flex min-h-screen w-full flex-col gap-6 p-6 ${
        aiSidebarOpen && view === 'wizard' ? 'max-w-[1500px]' : 'max-w-5xl'
      }`}
    >
      <header className="flex flex-wrap items-center justify-between gap-4">
        <div className="flex items-center gap-2">
          <div className="flex size-9 items-center justify-center rounded-lg bg-primary text-primary-foreground">
            <Package className="size-5" />
          </div>
          <div>
            <h1 className="font-heading text-lg font-semibold">
              Linglong 工程构建器
              {version && (
                <span className="ml-2 align-middle text-xs font-normal text-muted-foreground">
                  v{version}
                </span>
              )}
            </h1>
            <p className="text-sm text-muted-foreground">分步生成 linglong.yaml 并调用本地 ll-builder 构建</p>
          </div>
        </div>
        <div className="flex items-center gap-2">
          {view === 'wizard' && !aiSidebarOpen && (
            <Button variant="ghost" size="sm" onClick={() => setAiSidebarOpen(true)} title="打开 AI 对话栏">
              <Bot /> AI 助手
            </Button>
          )}
          <ToolBadge status={toolStatus} />
          {view === 'wizard' && (
            <>
              <Button
                variant="outline"
                size="sm"
                onClick={openInFileManager}
                title="用系统文件管理器打开项目目录，并选中 linglong.yaml"
              >
                <FolderOpen /> 文件管理器
              </Button>
              <Button
                variant="outline"
                size="sm"
                onClick={() => setAdvanced((v) => !v)}
              >
                {advanced ? '切换到入门视图' : '切换到高级视图'}
              </Button>
              <Button variant="ghost" size="sm" onClick={goHome}>
                <Home /> 首页
              </Button>
            </>
          )}
        </div>
      </header>

      {notice && (
        <div
          key={notice.key}
          role="alert"
          className="sticky top-0 z-30 flex items-start justify-between gap-2 rounded-md border border-destructive/50 bg-destructive/10 px-3 py-2 text-sm text-destructive backdrop-blur-md"
        >
          <span>
            {notice.text}
            {notice.links?.map((link, i) => (
              <span key={`${link.stateKey}-${i}`}>
                {i > 0 && '、'}
                <button
                  type="button"
                  className="cursor-pointer font-medium underline underline-offset-2 hover:opacity-70"
                  title={`跳转到「${link.label}」`}
                  onClick={() => jumpToField(link)}
                >
                  {link.label}
                </button>
              </span>
            ))}
          </span>
          <button
            type="button"
            aria-label="关闭提示"
            className="cursor-pointer rounded p-0.5 hover:bg-destructive/20"
            onClick={() => setNotice(null)}
          >
            ✕
          </button>
        </div>
      )}

      {view === 'home' ? (
        <main className="flex-1">
          <StepHome
            recent={recent}
            root={projectRoot}
            onCreateNew={handleCreateNew}
            onImportNew={handleImportNew}
            onOpenExisting={handleOpenExisting}
            onOpenRecent={handleOpenRecent}
          />
        </main>
      ) : view === 'create' ? (
        <main className="flex-1">
          <StepCreate
            templates={templates}
            root={projectRoot}
            onBack={goHome}
            onCreate={handleCreate}
            onChangeRoot={handleChangeRoot}
          />
        </main>
      ) : view === 'import' ? (
        <main className="flex-1">
          <StepImport
            root={projectRoot}
            onBack={goHome}
            onImport={handleImport}
            onChangeRoot={handleChangeRoot}
          />
        </main>
      ) : view === 'ai' ? (
        <main className="flex-1">
          <AiPanel onBack={backFromAI} />
        </main>
      ) : (
        <div className="flex items-start gap-6">
          <div className="flex min-w-0 flex-1 flex-col gap-6">
        <>
          <StepIndicator current={step} />

          <Separator />

          <main className="flex-1">
            {step === 0 && <StepBasic value={state} onChange={patch} advanced={advanced} />}
            {step === 1 && <StepBuildEnv value={state} onChange={patch} advanced={advanced} />}
            {step === 2 && (
              <StepSource
                value={state}
                onChange={patch}
                building={building}
                buildLog={buildLog}
                debugLog={debugLog}
                onDebugLogChange={setDebugLog}
                onBuild={doBuild}
                advanced={advanced}
              />
            )}
            {step === 3 && (
              <StepExport
                value={state}
                onChange={patch}
                onRun={doTestRun}
                onStop={doStopRun}
                onExport={doExport}
                running={running}
                exporting={exporting}
                runOnce={runOnce}
                hasWailsBackend={hasWailsBackend()}
                exportLog={exportLog}
                advanced={advanced}
              />
            )}

            {Object.values(errors).length > 0 && <StepErrors errors={errors} />}
          </main>

          <footer className="flex items-center justify-between border-t pt-4">
            <Button variant="ghost" onClick={back} disabled={step === 0}>
              <ChevronLeft /> 上一步
            </Button>

            {step < STEPS.length - 1 && (
              <Button onClick={next}>
                下一步 <ChevronRight />
              </Button>
            )}
          </footer>
        </>
          </div>
          {aiSidebarOpen && (
            <AiChatSidebar
              dir={projectDir}
              yaml={generateYaml(state)}
              profile={profileContent(state)}
              buildLog={buildLog}
              exportLog={exportLog}
              onOpenSettings={openAISettings}
              onBeforeSend={beforeAISend}
              onProjectChanged={() => {
                // 本轮 AI 改过字段时沿用 ai:config 的具体提示，否则用通用文案。
                const specific = aiConfigNoticeRef.current
                aiConfigNoticeRef.current = null
                void reloadProjectFromDisk(specific ?? undefined)
              }}
              onTurnEnd={resetAIRun}
              onClose={() => setAiSidebarOpen(false)}
            />
          )}
        </div>
      )}

      {/* 服务端模式（headless）下没有系统对话框，用目录浏览弹窗替代。
          默认从家目录开始浏览（DirectoryPicker 内调用 HomeDir）。 */}
      <DirectoryPicker
        open={picker !== null}
        title={
          picker === 'project'
            ? '打开已有项目（服务端模式）'
            : '选择新建项目保存位置（服务端模式）'
        }
        confirmLabel={picker === 'project' ? '打开此目录' : '选择此目录'}
        requireProject={picker === 'project'}
        onConfirm={(dir) => {
          const kind = picker
          setPicker(null)
          if (kind === 'project') {
            openProjectIntoWizard(dir)
          } else if (kind === 'root' && dir) {
            setProjectRoot(dir)
          }
        }}
        onCancel={() => setPicker(null)}
      />
    </div>
  )
}

/** ll-builder 状态指示：界面只显示一个状态小点，版本信息悬浮显示。 */
function ToolBadge({ status }: { status: { available: boolean; version: string; message: string } }) {
  const ok = status.available
  const label = ok ? `ll-builder ${status.version}` : `ll-builder 未安装${status.message ? `：${status.message}` : ''}`
  // `ll-builder --version` 输出形如「如意玲珑构建工具版本1.14.0」，界面只显示版本号本体。
  const versionText = status.version.match(/\d+\.\d+(?:\.\d+)*/)?.[0] ?? status.version.trim()
  return (
    <TooltipProvider>
      <Tooltip>
        <TooltipTrigger asChild>
          <button
            type="button"
            className="flex cursor-pointer items-center gap-1.5 rounded-md px-1.5 py-1 text-xs text-muted-foreground transition-colors hover:bg-accent hover:text-accent-foreground"
            aria-label={label}
          >
            <span
              className={`block size-2 shrink-0 rounded-full ${ok ? 'bg-emerald-500' : 'bg-destructive'}`}
            />
            <span className="font-mono">{ok ? `ll-builder ${versionText}` : 'll-builder 未安装'}</span>
          </button>
        </TooltipTrigger>
        <TooltipContent>{label}</TooltipContent>
      </Tooltip>
    </TooltipProvider>
  )
}

function StepErrors({ errors }: { errors: Record<string, string> }) {
  const list = Object.values(errors)
  if (list.length === 0) return null
  return (
    <div className="rounded-lg border border-destructive/40 bg-destructive/10 px-3 py-2 text-sm text-destructive">
      {list.map((m, i) => (
        <div key={i}>· {m}</div>
      ))}
    </div>
  )
}