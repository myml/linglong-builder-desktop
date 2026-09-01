import { useState } from 'react'
import { FolderOpen, GitPullRequest, History, Plus } from 'lucide-react'

import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import type { RecentProject } from '@/lib/backend'

function errText(e: unknown): string {
  return e instanceof Error ? e.message : String(e)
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
            <CardDescription>最近打开或创建的项目，点击即可继续编辑。</CardDescription>
          </CardHeader>
          <CardContent>
            <div className="grid gap-2">
              {recent.map((r) => (
                <button
                  key={r.dir}
                  type="button"
                  disabled={busy}
                  onClick={() => run(() => onOpenRecent(r.dir))}
                  className="flex items-center justify-between gap-2 rounded-lg border border-border px-3 py-2 text-left transition-colors hover:bg-muted/40 disabled:opacity-60"
                >
                  <span className="flex min-w-0 items-center gap-2">
                    <History className="size-4 shrink-0 text-muted-foreground" />
                    <span className="font-medium">{r.name}</span>
                  </span>
                  <span className="truncate font-mono text-xs text-muted-foreground">{r.dir}</span>
                </button>
              ))}
            </div>
          </CardContent>
        </Card>
      )}
    </div>
  )
}
