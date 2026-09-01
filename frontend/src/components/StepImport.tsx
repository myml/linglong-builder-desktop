import { useState } from 'react'
import { ChevronLeft, FolderOpen, GitPullRequest, Loader2 } from 'lucide-react'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'

function errText(e: unknown): string {
  return e instanceof Error ? e.message : String(e)
}

/**
 * 导入项目页：输入 Git 仓库地址（可更改保存位置），提交后由后端执行 git clone
 * 到保存位置下的同名子目录；若仓库没有 linglong.yaml 会自动补一个空模板，
 * 克隆完成后进入向导。
 */
export function StepImport({
  root,
  onBack,
  onImport,
  onChangeRoot,
}: {
  /** 导入项目的保存位置（根目录，绝对路径），用于提示与克隆。 */
  root: string
  onBack: () => void
  onImport: (gitUrl: string) => Promise<void>
  /** 弹窗选择新的保存位置（根目录），由父组件更新。 */
  onChangeRoot: () => Promise<void>
}) {
  const [url, setUrl] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  const changeRoot = async () => {
    setError('')
    try {
      await onChangeRoot()
    } catch (e) {
      setError(errText(e))
    }
  }

  const submit = async () => {
    const trimmed = url.trim()
    if (!trimmed) {
      setError('请输入 Git 仓库地址')
      return
    }
    setBusy(true)
    setError('')
    try {
      await onImport(trimmed)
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
          <CardTitle>Git 仓库地址</CardTitle>
          <CardDescription>
            输入 Git 地址，将克隆到下方目录下的同名子目录；若仓库没有 linglong.yaml，会自动放入一个空模板。
          </CardDescription>
        </CardHeader>
        <CardContent>
          <div className="grid gap-3">
            <div className="grid gap-1">
              <Label htmlFor="import-project-root">保存位置</Label>
              <div className="flex gap-2">
                <Input
                  id="import-project-root"
                  value={root}
                  readOnly
                  disabled={busy}
                  className="font-mono"
                  aria-label="导入项目保存位置"
                />
                <Button
                  variant="outline"
                  onClick={changeRoot}
                  disabled={busy}
                  aria-label="更改保存位置"
                >
                  <FolderOpen /> 更改
                </Button>
              </div>
            </div>

            <div className="grid gap-1">
              <Label htmlFor="import-git-url">Git 地址</Label>
              <div className="flex gap-2">
                <Input
                  id="import-git-url"
                  value={url}
                  placeholder="https://github.com/org/repo.git"
                  autoFocus
                  disabled={busy}
                  onChange={(e) => setUrl(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') submit()
                  }}
                />
                <Button onClick={submit} disabled={busy}>
                  {busy ? <Loader2 className="animate-spin" /> : <GitPullRequest />} 导入项目
                </Button>
                <Button variant="ghost" onClick={onBack} disabled={busy}>
                  <ChevronLeft /> 返回
                </Button>
              </div>
            </div>
          </div>
        </CardContent>
      </Card>
    </div>
  )
}
