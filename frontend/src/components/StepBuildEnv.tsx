import { useMemo, useState } from 'react'
import { ChevronDown, ChevronUp, Plus, X } from 'lucide-react'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import {
  Card,
  CardAction,
  CardContent,
  CardHeader,
  CardTitle,
  CardDescription,
} from '@/components/ui/card'
import type { BuilderState, SourceItem, SourceKind } from '@/lib/types'

const KIND_LABELS: Record<SourceKind, string> = {
  git: 'Git 源码',
  local: '本地文件',
  archive: 'URL 归档',
  file: 'URL 文件',
}

const ADD_KINDS: SourceKind[] = ['git', 'local', 'archive', 'file']

/** 资源数量超过该阈值时，进入步骤默认收起列表，避免滚动很久才能点到「下一步」等底部按钮。 */
const COLLAPSE_THRESHOLD = 6

function SourceList({
  items,
  onItems,
}: {
  items: SourceItem[]
  onItems: (items: SourceItem[]) => void
}) {
  const update = (i: number, fn: (s: SourceItem) => SourceItem) => {
    onItems(items.map((s, idx) => (idx === i ? fn(s) : s)))
  }
  const add = (kind: SourceKind) => {
    onItems([...items, { kind, url: '', commit: '', digest: '', name: '' }])
  }
  return (
    <div className="grid gap-3">
      {items.map((s, i) => (
        <Card key={i}>
          <CardContent className="grid gap-3 sm:grid-cols-2">
            <div className="grid gap-1">
              <Label>类型</Label>
              <Select
                value={s.kind}
                onValueChange={(v) =>
                  update(i, (x) => ({ ...x, kind: v as SourceItem['kind'] }))
                }
              >
                <SelectTrigger className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {ADD_KINDS.map((k) => (
                    <SelectItem key={k} value={k}>
                      {KIND_LABELS[k]}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>

            <div className="grid gap-1">
              <Label>URL</Label>
              <Input
                value={s.url}
                placeholder={s.kind === 'local' ? '本地路径' : '源码 / 文件地址'}
                onChange={(e) => update(i, (x) => ({ ...x, url: e.target.value }))}
              />
            </div>

            {s.kind === 'git' && (
              <div className="grid gap-1">
                <Label>提交 / 分支</Label>
                <Input
                  value={s.commit}
                  placeholder="main / v1.0.0 / commit hash"
                  onChange={(e) => update(i, (x) => ({ ...x, commit: e.target.value }))}
                />
              </div>
            )}

            {s.kind !== 'git' && (
              <div className="grid gap-1">
                <Label>校验值 digest</Label>
                <Input
                  value={s.digest}
                  placeholder="sha256sum（可选）"
                  onChange={(e) => update(i, (x) => ({ ...x, digest: e.target.value }))}
                />
              </div>
            )}

            <div className="grid gap-1">
              <Label>名称（可选）</Label>
              <Input
                value={s.name}
                placeholder="source name"
                onChange={(e) => update(i, (x) => ({ ...x, name: e.target.value }))}
              />
            </div>

            <div className="flex items-end justify-end">
              <Button
                variant="ghost"
                size="icon"
                aria-label="删除"
                onClick={() => onItems(items.filter((_, idx) => idx !== i))}
              >
                <X />
              </Button>
            </div>
          </CardContent>
        </Card>
      ))}

      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="outline" className="w-full border-dashed">
            <Plus /> 添加资源
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="start" className="min-w-40">
          <DropdownMenuLabel>选择资源类型</DropdownMenuLabel>
          <DropdownMenuSeparator />
          {ADD_KINDS.map((k) => (
            <DropdownMenuItem key={k} onSelect={() => add(k)}>
              {KIND_LABELS[k]}
            </DropdownMenuItem>
          ))}
        </DropdownMenuContent>
      </DropdownMenu>
    </div>
  )
}

/** 资源卡片右上角的概览：按类型统计数量，并带展开 / 收起按钮。 */
function ResourceOverview({
  items,
  collapsed,
  onToggle,
}: {
  items: SourceItem[]
  collapsed: boolean
  onToggle: () => void
}) {
  const counts = useMemo(() => {
    const c: Record<SourceKind, number> = { git: 0, local: 0, archive: 0, file: 0 }
    for (const s of items) c[s.kind]++
    return c
  }, [items])

  const total = items.length
  const summary =
    total === 0
      ? '暂无资源'
      : `共 ${total} 项 · ${ADD_KINDS.filter((k) => counts[k] > 0)
          .map((k) => `${KIND_LABELS[k]} ×${counts[k]}`)
          .join(' · ')}`

  return (
    <div className="flex flex-wrap items-center justify-end gap-2">
      <span className="text-xs text-muted-foreground">{summary}</span>
      <Button
        type="button"
        variant="outline"
        size="sm"
        aria-expanded={!collapsed}
        onClick={onToggle}
      >
        {collapsed ? <ChevronDown /> : <ChevronUp />}
        {collapsed ? '展开' : '收起'}
      </Button>
    </div>
  )
}

export function StepBuildEnv({
  value,
  onChange,
  advanced,
}: {
  value: BuilderState
  onChange: (patch: Partial<BuilderState>) => void
  advanced: boolean
}) {
  // 资源过多时默认收起，减少滚动距离；之后可随时用右上角按钮展开 / 收起。
  const [sourcesCollapsed, setSourcesCollapsed] = useState(
    () => value.sources.length > COLLAPSE_THRESHOLD,
  )

  return (
    <div className="grid gap-5">
      <Card>
        <CardHeader>
          <CardTitle>构建环境</CardTitle>
          <CardDescription>选择构建时使用的精简基础环境与运行时环境。</CardDescription>
        </CardHeader>
        <CardContent className="grid max-w-2xl gap-5">
          <div className="grid gap-1.5">
            <Label htmlFor="base">Base 基础环境 *</Label>
            <Input
              id="base"
              data-field="base"
              value={value.base}
              placeholder="org.deepin.base"
              onChange={(e) => onChange({ base: e.target.value })}
            />
            <p className="text-xs text-muted-foreground">
              构建时使用的精简基础环境，例如 org.deepin.base 或 org.deepin.base/23。
            </p>
          </div>

          <div className="grid gap-1.5">
            <Label htmlFor="runtime">runtime 运行时（可选）</Label>
            <Input
              id="runtime"
              data-field="runtime"
              value={value.runtime}
              placeholder="org.deepin.Runtime"
              onChange={(e) => onChange({ runtime: e.target.value })}
            />
            <p className="text-xs text-muted-foreground">
              运行时环境，为应用提供运行期依赖，例如 org.deepin.Runtime；可留空（部分应用不依赖 runtime）。
            </p>
          </div>
        </CardContent>
      </Card>

      {advanced && (
        <Card data-field="sources">
          <CardHeader>
            <CardTitle>资源</CardTitle>
            <CardDescription>
              Git 仓库、本地文件、URL 下载的归档 / 文件统称为资源，点击「添加资源」后选择类型。
            </CardDescription>
            <CardAction>
              <ResourceOverview
                items={value.sources}
                collapsed={sourcesCollapsed}
                onToggle={() => setSourcesCollapsed((v) => !v)}
              />
            </CardAction>
          </CardHeader>
          <CardContent>
            {sourcesCollapsed ? (
              <p className="text-sm text-muted-foreground">
                已收起 {value.sources.length} 项资源，点击「展开」查看详情。
              </p>
            ) : (
              <SourceList
                items={value.sources}
                onItems={(sources) => onChange({ sources })}
              />
            )}
          </CardContent>
        </Card>
      )}
    </div>
  )
}
