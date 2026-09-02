import { useCallback, useEffect, useState } from 'react'
import { ArrowUp, ChevronRight, File, Folder, Home, Loader2 } from 'lucide-react'

import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { cn } from '@/lib/utils'
import { getHomeDir, hasLinglongYaml, listDirectory } from '@/lib/backend'
import type { DirEntry } from '@/lib/backend'

export interface DirectoryPickerProps {
  open: boolean
  title: string
  /** 起始目录；不传时从后端返回的家目录开始。 */
  initialDir?: string
  /** 确认按钮文案，默认「选择此目录」。 */
  confirmLabel?: string
  /** 为 true 时确认前要求当前目录存在 linglong.yaml（打开已有项目场景），
   *  不满足则在弹窗内提示错误、不关闭弹窗。 */
  requireProject?: boolean
  onConfirm: (dir: string) => void
  onCancel: () => void
}

/**
 * 目录浏览弹窗：服务端模式（headless）下没有系统对话框，用它让用户
 * 在网页里浏览服务器文件系统并选择目录。桌面版仍走系统对话框，不经过这里。
 */
export function DirectoryPicker({
  open,
  title,
  initialDir,
  confirmLabel = '选择此目录',
  requireProject = false,
  onConfirm,
  onCancel,
}: DirectoryPickerProps) {
  const [current, setCurrent] = useState('')
  const [entries, setEntries] = useState<DirEntry[]>([])
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const [confirming, setConfirming] = useState(false)
  const [confirmError, setConfirmError] = useState('')

  const load = useCallback(async (dir: string) => {
    setLoading(true)
    setError('')
    setConfirmError('')
    setCurrent(dir)
    try {
      const list = await listDirectory(dir)
      setEntries(list)
    } catch (e) {
      setError(String(e))
      setEntries([])
    } finally {
      setLoading(false)
    }
  }, [])

  const handleConfirm = async () => {
    if (!current) return
    if (requireProject) {
      setConfirming(true)
      setConfirmError('')
      let ok = false
      try {
        ok = await hasLinglongYaml(current)
      } catch (e) {
        setConfirmError(String(e))
        setConfirming(false)
        return
      }
      if (!ok) {
        setConfirmError('该目录中没有 linglong.yaml，不是有效的项目，请进入包含 linglong.yaml 的目录。')
        setConfirming(false)
        return
      }
      setConfirming(false)
    }
    onConfirm(current)
  }

  // 每次打开时初始化起始目录
  useEffect(() => {
    if (!open) return
    // 切换场景/重新打开时清掉上次的确认状态，避免「检查中…」残留。
    setConfirming(false)
    setConfirmError('')
    let cancelled = false
    ;(async () => {
      const start = initialDir?.trim()
      if (start) {
        if (!cancelled) load(start)
        return
      }
      const home = (await getHomeDir()) || '/'
      if (!cancelled) load(home)
    })()
    return () => {
      cancelled = true
    }
  }, [open, initialDir, load])

  // 路径分段（面包屑）："/a/b/c" -> ["a", "b", "c"]
  const crumbs = current.split('/').filter(Boolean)
  const goToCrumb = (index: number) => {
    load('/' + crumbs.slice(0, index + 1).join('/'))
  }
  const goUp = () => {
    const parent = current.replace(/\/+$/, '').split('/').slice(0, -1).join('/')
    load(parent || '/')
  }
  const goRoot = () => load('/')

  const dirs = entries.filter((e) => e.isDir)
  const files = entries.filter((e) => !e.isDir)

  return (
    <Dialog open={open} onOpenChange={(o) => { if (!o) onCancel() }}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
        </DialogHeader>

        {/* 路径栏：根目录 / 上级 / 面包屑 */}
        <div className="flex items-center gap-1 rounded-md border bg-muted/40 px-2 py-1.5">
          <Button
            variant="ghost"
            size="icon"
            className="size-7 shrink-0"
            title="根目录 /"
            onClick={goRoot}
          >
            <Home className="size-4" />
          </Button>
          <Button
            variant="ghost"
            size="icon"
            className="size-7 shrink-0"
            title="上级目录"
            onClick={goUp}
          >
            <ArrowUp className="size-4" />
          </Button>
          <div className="flex min-w-0 flex-1 flex-wrap items-center gap-0.5 overflow-x-auto">
            {crumbs.length === 0 ? (
              <span className="text-sm text-muted-foreground">/</span>
            ) : (
              crumbs.map((c, i) => (
                <span key={i} className="flex items-center whitespace-nowrap">
                  <button
                    type="button"
                    className={cn(
                      'rounded px-1 py-0.5 text-sm hover:bg-muted',
                      i === crumbs.length - 1 && 'font-medium text-foreground',
                    )}
                    onClick={() => goToCrumb(i)}
                  >
                    {c}
                  </button>
                  {i < crumbs.length - 1 && (
                    <ChevronRight className="size-3 text-muted-foreground" />
                  )}
                </span>
              ))
            )}
          </div>
        </div>

        {/* 目录 / 文件列表：单击目录进入 */}
        <div className="h-64 overflow-y-auto rounded-md border">
          {loading ? (
            <div className="flex h-full items-center justify-center gap-2 text-sm text-muted-foreground">
              <Loader2 className="size-4 animate-spin" /> 加载中…
            </div>
          ) : error ? (
            <div className="p-3 text-sm text-destructive">{error}</div>
          ) : (
            <ul className="p-1">
              {dirs.length === 0 && files.length === 0 && (
                <li className="px-3 py-2 text-sm text-muted-foreground">（空目录）</li>
              )}
              {dirs.map((d) => (
                <li key={d.path}>
                  <button
                    type="button"
                    className="flex w-full items-center gap-2 rounded px-2 py-1.5 text-left text-sm hover:bg-accent"
                    onClick={() => load(d.path)}
                  >
                    <Folder className="size-4 shrink-0 text-sky-500" />
                    <span className="truncate">{d.name}</span>
                    <ChevronRight className="ml-auto size-3 shrink-0 text-muted-foreground" />
                  </button>
                </li>
              ))}
              {files.map((f) => (
                <li
                  key={f.path}
                  className="flex items-center gap-2 rounded px-2 py-1.5 text-sm text-muted-foreground"
                >
                  <File className="size-4 shrink-0" />
                  <span className="truncate">{f.name}</span>
                </li>
              ))}
            </ul>
          )}
        </div>

        <div className="truncate text-xs text-muted-foreground">
          当前目录：{current || '—'}
        </div>

        {confirmError && (
          <div
            role="alert"
            className="rounded-md border border-destructive/50 bg-destructive/10 px-3 py-2 text-sm text-destructive"
          >
            {confirmError}
          </div>
        )}

        <DialogFooter>
          <Button variant="outline" onClick={onCancel}>取消</Button>
          <Button onClick={handleConfirm} disabled={!current || loading || confirming}>
            {confirming ? '检查中…' : confirmLabel}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
