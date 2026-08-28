import { useState } from 'react'
import { ChevronLeft, FolderOpen, FolderPlus, Loader2 } from 'lucide-react'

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
import { StepTemplate } from '@/components/StepTemplate'
import type { TemplateDef } from '@/lib/templates'

function errText(e: unknown): string {
  return e instanceof Error ? e.message : String(e)
}

/**
 * 新建项目页：填写项目名（可更改保存位置）+ 选择模板，两者都确认后才创建项目目录并进入向导。
 * 打开现有项目不经过此页，因此不可能在此选择模板。
 */
export function StepCreate({
  templates,
  root,
  onBack,
  onCreate,
  onChangeRoot,
}: {
  templates: TemplateDef[]
  /** 新建项目的保存位置（根目录，绝对路径），用于提示与创建。 */
  root: string
  onBack: () => void
  onCreate: (name: string, templateId: string) => Promise<void>
  /** 弹窗选择新的保存位置（根目录），由父组件更新。 */
  onChangeRoot: () => Promise<void>
}) {
  // 默认选中「空模板」或列表第一个模板。
  const [selected, setSelected] = useState(
    () => templates.find((t) => t.id === 'empty')?.id ?? templates[0]?.id ?? '',
  )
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

  const submit = async () => {
    const trimmed = name.trim()
    if (!trimmed) {
      setError('请输入项目名')
      return
    }
    if (/[\\/]/.test(trimmed) || trimmed === '.' || trimmed === '..') {
      setError('项目名不能包含 / 或 \\ 字符')
      return
    }
    if (!selected) {
      setError('请先选择一个模板')
      return
    }
    setBusy(true)
    setError('')
    try {
      await onCreate(trimmed, selected)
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
          <CardTitle>项目名</CardTitle>
          <CardDescription>项目将保存在下方目录下的同名子目录中，可点击「更改」选择其它保存位置。</CardDescription>
        </CardHeader>
        <CardContent>
          <div className="grid gap-3">
            <div className="grid gap-1">
              <Label htmlFor="new-project-root">保存位置</Label>
              <div className="flex gap-2">
                <Input
                  id="new-project-root"
                  value={root}
                  readOnly
                  disabled={busy}
                  className="font-mono"
                  aria-label="项目保存位置"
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
              <Label htmlFor="new-project-name">项目名</Label>
              <div className="flex gap-2">
                <Input
                  id="new-project-name"
                  value={name}
                  placeholder="my-app"
                  autoFocus
                  disabled={busy}
                  onChange={(e) => setName(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') submit()
                  }}
                />
                <Button onClick={submit} disabled={busy}>
                  {busy ? <Loader2 className="animate-spin" /> : <FolderPlus />} 创建项目
                </Button>
                <Button variant="ghost" onClick={onBack} disabled={busy}>
                  <ChevronLeft /> 返回
                </Button>
              </div>
            </div>
          </div>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>选择模板</CardTitle>
          <CardDescription>
            作为新项目的初始配置，模板自带的源码骨架、图标等文件会一并复制进项目目录。
          </CardDescription>
        </CardHeader>
        <CardContent>
          <StepTemplate
            templates={templates}
            value={{ template: selected }}
            onChange={setSelected}
          />
        </CardContent>
      </Card>
    </div>
  )
}
