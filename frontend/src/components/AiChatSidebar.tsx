import { useCallback, useEffect, useRef, useState } from 'react'
import { Bot, Eraser, Loader2, SendHorizontal, Settings2, Wrench, X } from 'lucide-react'

import { Button } from '@/components/ui/button'
import { Textarea } from '@/components/ui/textarea'
import { Markdown } from '@/components/Markdown'
import {
  aiChat,
  getAISettings,
  saveProfile,
  subscribeAIChunk,
  subscribeAIGate,
  subscribeAIReason,
  subscribeAIOptions,
  subscribeAITool,
  subscribeAIToolStart,
} from '@/lib/backend'
import type { AIChatMessage } from '@/lib/backend'

/** 空状态下的建议提问：label 是按钮上的单行短文案，prompt 是点击后真正发送的内容。 */
const SUGGESTIONS: { label: string; prompt: string }[] = [
  {
    label: '检查项目配置和构建脚本',
    prompt: '帮我看看当前项目的 linglong.yaml 和构建脚本有什么问题',
  },
  {
    label: '改配置后重新构建',
    prompt: '检查 linglong.yaml，把不对的地方改好，然后重新运行构建',
  },
  {
    label: '构建失败排查日志',
    prompt: '执行一次构建，如果失败请根据日志定位原因并给出修复方案',
  },
  {
    label: '解释 ll-builder 报错',
    prompt: '解释一下 ll-builder 的常见报错和框架概念',
  },
]

/** 对话里按时间顺序排列的一条过程记录：一段思考，或一次工具调用。 */
type ChatItem =
  | { kind: 'reason'; text: string }
  | { kind: 'tool'; name: string; summary: string; running: boolean }

/** 工具名到界面标签的映射（结果摘要里已包含文件路径，不再展示文件内容）。 */
const TOOL_LABEL: Record<string, string> = {
  read_file: '读取文件',
  write_file: '写入文件',
  list_files: '列出目录',
  build: '构建',
  export: '导出',
  run: '试运行',
  stop: '停止运行',
  suggest: '快捷选项',
}

interface ChatTurn {
  /** 用户/助手消息没有 kind（与 NoticeTurn 区分）。 */
  kind?: undefined
  role: 'user' | 'assistant'
  content: string
  /** 思考与工具调用按实际发生顺序交替排列（仅 assistant）。 */
  items?: ChatItem[]
  /** 出错时展示为告警样式。 */
  error?: boolean
  /** 正在流式输出中。 */
  pending?: boolean
}

/**
 * 只给界面看的提示行（灰色小字）：如「表单已自动保存」「写入被拦截」。
 * 它不会出现在发给后端的历史里——历史只由 user / assistant 消息组成。
 */
interface NoticeTurn {
  kind: 'notice'
  content: string
  /** 后端门禁拦截（ai:gate）：用警示样式展示。 */
  gate?: boolean
}

/** 对话里的一条记录：用户/助手消息，或一条界面提示行。 */
type TimelineTurn = ChatTurn | NoticeTurn

/** 类型守卫：判断是不是只给界面看的提示行。 */
function isNotice(t: TimelineTurn): t is NoticeTurn {
  return t.kind === 'notice'
}

interface AiChatSidebarProps {
  /** 项目目录：AI 工具（读/写文件、build、export）的工作范围。 */
  dir: string
  /** 当前表单生成的 linglong.yaml，作为对话上下文。 */
  yaml: string
  /** 构建脚本 + 环境变量（profile 内容），对话前同步到项目目录。 */
  profile: string
  /** 最近一次构建日志。 */
  buildLog: string[]
  /** 测试运行 / 导出日志。 */
  exportLog: string[]
  /** 打开 AI 服务设置页（齿轮入口）。 */
  onOpenSettings: () => void
  /**
   * 发送前回调：父组件借此把表单当前内容自动写盘（有变化才写），
   * 返回要作为本轮系统通知传给后端的文本（空串表示无需通知）。
   */
  onBeforeSend?: () => Promise<string>
  /** AI 这一轮改过项目文件后回调：让父组件重新读取 linglong.yaml 刷新表单。 */
  onProjectChanged: () => void
  /** 一轮对话结束（成功/失败/中断都算）回调：父组件据此复位「运行中」状态。 */
  onTurnEnd: () => void
  /** 收起侧边栏。 */
  onClose: () => void
}

/**
 * 打开项目后固定在右侧的 AI 对话栏：可以和 AI 多轮沟通，
 * AI 可调用工具读取/修改项目文件、执行构建与导出。
 */
export function AiChatSidebar({
  dir,
  yaml,
  profile,
  buildLog,
  exportLog,
  onOpenSettings,
  onBeforeSend,
  onProjectChanged,
  onTurnEnd,
  onClose,
}: AiChatSidebarProps) {
  const [turns, setTurns] = useState<TimelineTurn[]>([])
  // AI 通过 suggest 工具给的快捷选项：显示在输入框上方，点一下等于发送该文本；
  // 用户如果不点而是自己输入并发送，则清空这些按钮。
  const [quickOptions, setQuickOptions] = useState<string[]>([])
  const [input, setInput] = useState('')
  const [busy, setBusy] = useState(false)
  // AI 服务是否已配置（未配置时设置按钮显示红色，引导用户先配置）。
  const [configured, setConfigured] = useState<boolean | null>(null)
  const sessionRef = useRef('')
  // 本轮 AI 是否用 write_file 改过项目文件（结束后通知父组件刷新表单）。
  const wroteFilesRef = useRef(false)
  // 本轮已经展示过的门禁拦截提示（同一 gate + message 只显示 1 次），
  // 每轮开始 / 结束 / 清空对话时重置。
  const gateSeenRef = useRef<Set<string>>(new Set())
  const listRef = useRef<HTMLDivElement>(null)

  /** 更新当前正在流式输出的助手消息（流式事件与最终回复共用）。 */
  const patchPending = useCallback((fn: (t: ChatTurn) => ChatTurn) => {
    setTurns((ts) => {
      const idx = ts.findIndex((t) => !isNotice(t) && t.pending)
      if (idx < 0) return ts
      const cur = ts[idx]
      if (isNotice(cur)) return ts
      const next = ts.slice()
      next[idx] = fn(cur)
      return next
    })
  }, [])

  // 读取已保存的配置状态；从设置页返回时组件重新挂载，会再次读取。
  useEffect(() => {
    getAISettings()
      .then((s) => setConfigured(!!s.baseURL.trim() && !!s.model.trim()))
      .catch(() => setConfigured(false))
  }, [])

  // 订阅后端流式事件：只处理当前会话（sessionRef）的增量。
  useEffect(() => {
    const offChunk = subscribeAIChunk((session, text) => {
      if (session !== sessionRef.current) return
      patchPending((t) => ({ ...t, content: t.content + text }))
    })
    const offReason = subscribeAIReason((session, text) => {
      if (session !== sessionRef.current || !text) return
      patchPending((t) => {
        const items = [...(t.items ?? [])]
        const last = items[items.length - 1]
        // 连续的思考增量累加成一段：中间插入工具调用后就会新起一段。
        if (last && last.kind === 'reason') {
          items[items.length - 1] = { kind: 'reason', text: last.text + text }
        } else {
          items.push({ kind: 'reason', text })
        }
        return { ...t, items }
      })
    })
    const offOptions = subscribeAIOptions((session, options) => {
      if (session !== sessionRef.current) return
      setQuickOptions(options)
    })
    const offToolStart = subscribeAIToolStart((session, name) => {
      if (session !== sessionRef.current) return
      patchPending((t) => ({
        ...t,
        items: [...(t.items ?? []), { kind: 'tool', name, summary: '执行中…', running: true }],
      }))
    })
    const offTool = subscribeAITool((session, name, summary) => {
      if (session !== sessionRef.current) return
      if (name === 'write_file') wroteFilesRef.current = true
      patchPending((t) => {
        const items = [...(t.items ?? [])]
        // 把最近一条同名的「执行中」占位替换成结果，保证顺序不乱。
        let idx = -1
        for (let i = items.length - 1; i >= 0; i--) {
          const it = items[i]
          if (it.kind === 'tool' && it.name === name && it.running) {
            idx = i
            break
          }
        }
        const next: ChatItem = { kind: 'tool', name, summary, running: false }
        if (idx >= 0) items[idx] = next
        else items.push(next)
        return { ...t, items }
      })
    })
    // 后端写盘门禁拦截（如缺少安装脚本）：在对话里追加一条警示提示行。
    // 同一轮同一 gate + message 只显示 1 次，避免 AI 反复重试刷屏。
    const offGate = subscribeAIGate((session, gate, message) => {
      if (session !== sessionRef.current) return
      const key = JSON.stringify([gate, message])
      if (gateSeenRef.current.has(key)) return
      gateSeenRef.current.add(key)
      setTurns((ts) => [
        ...ts,
        { kind: 'notice', gate: true, content: `⛔ 写入拦截：${message || gate}` },
      ])
    })
    return () => {
      offChunk()
      offReason()
      offOptions()
      offToolStart()
      offTool()
      offGate()
    }
  }, [patchPending])

  // 新消息或流式输出时自动滚到底部。
  useEffect(() => {
    const el = listRef.current
    if (el) el.scrollTop = el.scrollHeight
  }, [turns, busy])

  const send = async (textArg?: string) => {
    const text = (textArg ?? input).trim()
    if (!text || busy) return
    if (textArg === undefined) setInput('')
    // 用户已经用别的方式继续对话了：快捷选项立即失效。
    setQuickOptions([])

    // 发给后端的历史 = 已有对话（去掉界面提示行 / 错误 / 空消息）+ 本次用户输入。
    const history: AIChatMessage[] = [
      ...turns
        .filter((t): t is ChatTurn => !isNotice(t) && !t.error && t.content.trim() !== '')
        .map((t) => ({ role: t.role, content: t.content })),
      { role: 'user', content: text },
    ]
    // 用户消息的插入位置：自动保存的提示行会插在它前面，所以先记下下标。
    const userIdx = turns.length
    setTurns((ts) => [
      ...ts,
      { role: 'user', content: text },
      { role: 'assistant', content: '', pending: true },
    ])
    setBusy(true)
    wroteFilesRef.current = false
    // 新一轮开始：门禁提示去重集合重置。
    gateSeenRef.current.clear()
    const session = `chat-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`
    sessionRef.current = session

    // 日志上下文：优先构建日志，其次导出日志。
    const kind = buildLog.length > 0 ? 'build' : exportLog.length > 0 ? 'export' : ''
    const log = kind === 'build' ? buildLog.join('\n') : kind === 'export' ? exportLog.join('\n') : ''

    try {
      // 先同步 profile（环境变量/前置命令），让 AI 的 build/export 工具使用当前表单配置。
      try {
        await saveProfile(dir, profile)
      } catch {
        // 浏览器模式等场景忽略，不影响对话。
      }
      // 再自动保存表单：表单与磁盘不一致时先写盘，避免 AI 按旧磁盘内容覆盖用户的编辑。
      // onBeforeSend 返回本轮要作为 system 通知传给后端的文本（无需通知时为空串）。
      let notice = ''
      if (onBeforeSend) {
        try {
          notice = (await onBeforeSend()) ?? ''
        } catch {
          // 自动保存本身出问题也不阻塞对话（后端会看到磁盘内容可能过期）。
          notice = ''
        }
      }
      if (notice) {
        // 界面提示行：只给用户看，不进入上面构造的 history。
        const failed = notice.includes('自动保存失败')
        setTurns((ts) => {
          const next = ts.slice()
          next.splice(userIdx, 0, {
            kind: 'notice',
            content: failed
              ? '· 表单自动保存失败，磁盘内容可能落后于表单'
              : '· 表单已自动保存到 linglong.yaml',
          })
          return next
        })
      }
      const reply = await aiChat(session, dir, yaml, profile, kind, log, notice, history)
      patchPending((t) => ({
        ...t,
        content: reply || t.content || '（AI 没有返回内容）',
        pending: false,
      }))
    } catch (e) {
      const msg = e instanceof Error ? e.message : String(e)
      patchPending((t) => ({
        ...t,
        content: `⚠️ ${msg}`,
        error: true,
        pending: false,
      }))
    } finally {
      setBusy(false)
      sessionRef.current = ''
      // 本轮结束：门禁提示去重集合重置（下一轮重新展示）。
      gateSeenRef.current.clear()
      // 无论成功、失败还是中断，都让父组件复位 AI 触发的「运行中」状态。
      onTurnEnd()
      // AI 改过项目文件：通知父组件重新读取 linglong.yaml，让表单/预览即时同步。
      if (wroteFilesRef.current) {
        wroteFilesRef.current = false
        onProjectChanged()
      }
    }
  }

  const clear = () => {
    if (busy) return
    setTurns([])
    setQuickOptions([])
    gateSeenRef.current.clear()
  }

  return (
    <aside className="sticky top-2 flex h-[calc(100vh-10rem)] min-h-[380px] w-[380px] shrink-0 flex-col rounded-xl border bg-card">
      <div className="flex items-center justify-between gap-2 border-b px-3 py-2">
        <div className="flex min-w-0 items-center gap-2">
          <div className="flex size-7 shrink-0 items-center justify-center rounded-md bg-primary text-primary-foreground">
            <Bot className="size-4" />
          </div>
          <div className="min-w-0">
            <div className="text-sm font-semibold">AI 助手</div>
            <div className="truncate text-xs text-muted-foreground" title={dir}>
              可读取/修改项目文件、执行构建与导出
            </div>
          </div>
        </div>
        <div className="flex shrink-0 items-center gap-1">
          <Button variant="ghost" size="sm" onClick={clear} disabled={busy || turns.length === 0} title="清空对话">
            <Eraser />
          </Button>
          <Button
            variant="ghost"
            size="sm"
            onClick={onOpenSettings}
            title={configured === false ? '尚未配置 AI 服务，点击配置 Base URL / 模型 / API Key' : 'AI 服务设置'}
            className="relative"
          >
            <Settings2 className={configured === false ? 'text-destructive' : ''} />
            {configured === false && (
              <span className="absolute top-1 right-1 size-2 rounded-full bg-destructive" />
            )}
          </Button>
          <Button variant="ghost" size="sm" onClick={onClose} title="收起侧边栏">
            <X />
          </Button>
        </div>
      </div>

      <div ref={listRef} className="flex-1 overflow-y-auto px-3 py-3">
        {turns.length === 0 ? (
          <div className="flex flex-col gap-2 text-sm text-muted-foreground">
            {configured === false && (
              <button
                type="button"
                onClick={onOpenSettings}
                className="cursor-pointer rounded-md border border-destructive/40 bg-destructive/10 px-2.5 py-2 text-left text-destructive"
              >
                尚未配置 AI 服务，点此填写 Base URL / 模型 / API Key
              </button>
            )}
            <p>可以让我（点一下直接发送）：</p>
            <div className="flex flex-col gap-1.5">
              {SUGGESTIONS.map((s) => (
                <button
                  key={s.label}
                  type="button"
                  disabled={busy}
                  title={s.prompt}
                  onClick={() => void send(s.prompt)}
                  className="cursor-pointer truncate rounded-md border bg-background px-2.5 py-2 text-left text-sm whitespace-nowrap text-foreground transition-colors hover:bg-accent hover:text-accent-foreground disabled:cursor-not-allowed disabled:opacity-50"
                >
                  {s.label}
                </button>
              ))}
            </div>
          </div>
        ) : (
          <div className="flex flex-col gap-3">
            {turns.map((t, i) =>
              isNotice(t) ? (
                // 提示行：灰色小字（门禁拦截用警示色），只是给用户看，不进入模型历史。
                <div
                  key={i}
                  className={
                    t.gate
                      ? 'rounded-md border border-destructive/40 bg-destructive/10 px-2 py-1 text-xs text-destructive'
                      : 'px-1 text-xs text-muted-foreground'
                  }
                >
                  {t.content}
                </div>
              ) : t.role === 'user' ? (
                <div key={i} className="flex justify-end">
                  <div className="max-w-[85%] rounded-lg rounded-br-sm bg-primary px-3 py-2 text-sm whitespace-pre-wrap text-primary-foreground">
                    {t.content}
                  </div>
                </div>
              ) : (
                <div key={i} className="flex flex-col gap-1.5">
                  {t.items?.map((it, j) =>
                    it.kind === 'reason' ? (
                      <details key={j} className="rounded-md border bg-muted/40 px-2 py-1.5">
                        <summary className="cursor-pointer select-none text-xs text-muted-foreground">
                          💭 思考过程（{it.text.length} 字）
                        </summary>
                        <pre className="mt-1 max-h-40 overflow-y-auto whitespace-pre-wrap break-words font-mono text-xs text-muted-foreground">
                          {it.text}
                        </pre>
                      </details>
                    ) : (
                      <div
                        key={j}
                        className="flex items-center gap-1.5 rounded-md border bg-muted/30 px-2 py-1 font-mono text-xs text-muted-foreground"
                        title={`${TOOL_LABEL[it.name] ?? it.name}${it.summary ? `：${it.summary}` : ''}`}
                      >
                        {it.running ? (
                          <Loader2 className="size-3 shrink-0 animate-spin" />
                        ) : (
                          <Wrench className="size-3 shrink-0" />
                        )}
                        <span className="shrink-0">{TOOL_LABEL[it.name] ?? it.name}</span>
                        {it.summary && (
                          <>
                            <span className="shrink-0 opacity-50">·</span>
                            <span className="truncate">{it.summary}</span>
                          </>
                        )}
                      </div>
                    ),
                  )}
                  <div
                    className={
                      t.error
                        ? 'rounded-lg border border-destructive/40 bg-destructive/10 px-3 py-2 text-sm text-destructive'
                        : 'rounded-lg rounded-bl-sm border bg-muted/30 px-3 py-2'
                    }
                  >
                    {t.pending && !t.content ? (
                      <span className="flex items-center gap-2 text-sm text-muted-foreground">
                        <Loader2 className="size-3.5 animate-spin" /> 思考中…
                      </span>
                    ) : t.pending ? (
                      <p className="text-sm leading-relaxed whitespace-pre-wrap">{t.content}</p>
                    ) : (
                      <Markdown text={t.content} />
                    )}
                  </div>
                </div>
              ),
            )}
          </div>
        )}
      </div>

      <div className="border-t p-2">
        {quickOptions.length > 0 && (
          <div className="mb-2 flex flex-wrap gap-1.5">
            {quickOptions.map((o) => (
              <Button
                key={o}
                variant="outline"
                size="sm"
                disabled={busy}
                title={`发送：${o}`}
                onClick={() => void send(o)}
              >
                {o}
              </Button>
            ))}
          </div>
        )}
        <div className="flex items-end gap-2">
          <Textarea
            value={input}
            onChange={(e) => setInput(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                e.preventDefault()
                void send()
              }
            }}
            placeholder="和 AI 说说你的问题…"
            className="max-h-32 min-h-9 flex-1 resize-none py-1.5 text-sm"
            rows={1}
          />
          <Button size="sm" onClick={() => void send()} disabled={busy || input.trim() === ''} title="发送">
            {busy ? <Loader2 className="animate-spin" /> : <SendHorizontal />}
          </Button>
        </div>
      </div>
    </aside>
  )
}
