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
 * 从 Git 地址推断仓库名（与后端 repoNameFromURL 对齐）：
 * 去掉查询串/片段与结尾 .git，取路径最后一段；兼容 scp 风格 git@host:org/repo；
 * 只有 host 没有路径段时返回空字符串。
 */
function repoNameFromUrl(url: string): string {
  let u = url.trim().split(/[?#]/)[0].replace(/\/+$/, '')
  if (u.endsWith('.git')) u = u.slice(0, -4)
  let seg: string
  if (u.includes('://')) {
    const rest = u.slice(u.indexOf('://') + 3)
    const j = rest.indexOf('/')
    if (j < 0) return ''
    seg = rest.slice(j + 1)
  } else if (u.includes(':')) {
    seg = u.slice(u.indexOf(':') + 1)
  } else {
    seg = u
  }
  const last = seg.split('/').pop() ?? ''
  return last === '.' || last === '..' ? '' : last
}

/**
 * 导入项目页：输入 Git 仓库地址（可自定义项目名、更改保存位置），提交后由后端
 * 执行 git clone 到保存位置下；若仓库没有 linglong.yaml 会自动补一个空模板，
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
  onImport: (gitUrl: string, name: string) => Promise<void>
  /** 弹窗选择新的保存位置（根目录），由父组件更新。 */
  onChangeRoot: () => Promise<void>
}) {
  const [url, setUrl] = useState('')
  const [name, setName] = useState('')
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

  // Git 地址变化时，若项目名还空着，自动预填从地址推断出的名字（用户可改）。
  const changeUrl = (v: string) => {
    setUrl(v)
    if (!name.trim()) setName(repoNameFromUrl(v))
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
      await onImport(trimmed, name.trim())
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
            输入 Git 地址，将克隆到下方目录下；若仓库没有 linglong.yaml，会自动放入一个空模板。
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
              <Input
                id="import-git-url"
                value={url}
                placeholder="https://github.com/org/repo.git"
                autoFocus
                disabled={busy}
                onChange={(e) => changeUrl(e.target.value)}
              />
            </div>

            <div className="grid gap-1">
              <Label htmlFor="import-project-name">项目名</Label>
              <Input
                id="import-project-name"
                value={name}
                placeholder="留空则自动取 Git 地址最后一段"
                disabled={busy}
                onChange={(e) => setName(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') submit()
                }}
              />
            </div>

            <div className="flex gap-2">
              <Button onClick={submit} disabled={busy}>
                {busy ? <Loader2 className="animate-spin" /> : <GitPullRequest />} 导入项目
              </Button>
              <Button variant="ghost" onClick={onBack} disabled={busy}>
                <ChevronLeft /> 返回
              </Button>
            </div>
          </div>
        </CardContent>
      </Card>
    </div>
  )
}
