import { useState } from 'react'
import { Folder, FolderOpen, GitPullRequest, Package, Plus } from 'lucide-react'

import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { cn } from '@/lib/utils'
import type { RecentProject } from '@/lib/backend'

function errText(e: unknown): string {
  return e instanceof Error ? e.message : String(e)
}

/** 把「最近使用时间」格式化成卡片右上角的短文案（今天只显示时分）。 */
function formatUpdatedAt(unixSeconds: number): string {
  if (!unixSeconds) return ''
  const at = new Date(unixSeconds * 1000)
  if (Number.isNaN(at.getTime())) return ''
  const now = new Date()
  const startOfDay = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime()
  const days = Math.round((startOfDay(now) - startOfDay(at)) / 86_400_000)
  if (days <= 0) return at.toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit' })
  if (days === 1) return '昨天'
  if (days < 7) return `${days} 天前`
  if (at.getFullYear() === now.getFullYear()) return `${at.getMonth() + 1} 月 ${at.getDate()} 日`
  return `${at.getFullYear()} 年 ${at.getMonth() + 1} 月 ${at.getDate()} 日`
}

export function StepHome({
  recent,
  root,
  onCreateNew,
  onImportNew,
  onOpenExisting,
  onOpenRecent,
}: {
  recent: RecentProject[]
  /** 新建项目的根目录（绝对路径），用于提示。 */
  root: string
  /** 点击「新建项目」跳转到新建页（选择模板 + 项目名）。 */
  onCreateNew: () => void
  /** 点击「导入项目」跳转到导入页（输入 Git 地址）。 */
  onImportNew: () => void
  onOpenExisting: () => Promise<void>
  onOpenRecent: (dir: string) => Promise<void>
}) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  const run = async (fn: () => Promise<void>) => {
    setBusy(true)
    setError('')
    try {
      await fn()
    } catch (e) {
      setError(errText(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="grid gap-5">
      {error && (
        <div className="rounded-lg border border-destructive/40 bg-destructive/10 px-3 py-2 text-sm text-destructive">
          {error}
        </div>
      )}

      <Card>
        <CardHeader>
          <CardTitle>新建项目</CardTitle>
          <CardDescription>选择模板并输入项目名，将在 {root} 下创建项目目录并进入构建向导。</CardDescription>
        </CardHeader>
        <CardContent>
          <Button size="lg" disabled={busy} onClick={onCreateNew}>
            <Plus /> 新建项目
          </Button>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>导入项目</CardTitle>
          <CardDescription>输入 Git 仓库地址，将克隆到 {root} 下并进入构建向导；仓库没有 linglong.yaml 时自动补一个空模板。</CardDescription>
        </CardHeader>
        <CardContent>
          <Button size="lg" disabled={busy} onClick={onImportNew}>
            <GitPullRequest /> 导入项目
          </Button>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>打开现有项目</CardTitle>
          <CardDescription>选择磁盘上已有的项目目录（目录内需含 linglong.yaml）。</CardDescription>
        </CardHeader>
        <CardContent>
          <Button variant="outline" size="lg" disabled={busy} onClick={() => run(onOpenExisting)}>
            <FolderOpen /> 打开现有项目
          </Button>
        </CardContent>
      </Card>

      {recent.length > 0 && (
        <Card>
          <CardHeader>
            <CardTitle>最近项目</CardTitle>
            <CardDescription>最近打开或创建的项目，点击卡片继续编辑。</CardDescription>
          </CardHeader>
          <CardContent>
            <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
              {recent.map((r) => (
                <button
                  key={r.dir}
                  type="button"
                  disabled={busy}
                  onClick={() => run(() => onOpenRecent(r.dir))}
                  className="group flex h-full min-w-0 flex-col gap-3 rounded-xl border border-border bg-card p-3 text-left transition-colors outline-none hover:bg-muted/40 focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/40 disabled:cursor-progress disabled:opacity-60"
                >
                  <span className="flex items-start justify-between gap-2">
                    <span className="flex min-w-0 items-center gap-2">
                      <span className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-muted text-muted-foreground">
                        <Package className="size-4" />
                      </span>
                      <span className="grid min-w-0">
                        <span className="truncate font-medium" title={r.name}>
                          {r.name}
                        </span>
                        <span
                          className={cn(
                            'truncate font-mono text-xs',
                            r.id ? 'text-muted-foreground' : 'text-muted-foreground/60',
                          )}
                          title={r.id ? `应用ID：${r.id}` : '未设置应用 ID'}
                        >
                          {r.id || '未设置应用 ID'}
                        </span>
                      </span>
                    </span>
                    <span className="shrink-0 text-xs text-muted-foreground/70">
                      {formatUpdatedAt(r.updatedAt)}
                    </span>
                  </span>

                  <span
                    className={cn(
                      'line-clamp-2 min-h-10 text-sm',
                      r.description ? 'text-muted-foreground' : 'text-muted-foreground/60',
                    )}
                    title={r.description || '暂无应用介绍'}
                  >
                    {r.description || '暂无应用介绍'}
                  </span>

                  <span className="mt-auto flex min-w-0 items-center gap-1 border-t border-border/60 pt-2 text-xs text-muted-foreground/70">
                    <Folder className="size-3 shrink-0" />
                    <span className="truncate font-mono" title={r.dir}>
                      {r.dir}
                    </span>
                  </span>
                </button>
              ))}
            </div>
          </CardContent>
        </Card>
      )}
    </div>
  )
}
