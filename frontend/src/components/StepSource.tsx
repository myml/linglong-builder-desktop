import { useEffect, useRef } from 'react'
import { Hammer } from 'lucide-react'

import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { Card, CardContent, CardHeader, CardTitle, CardDescription } from '@/components/ui/card'
import { Textarea } from '@/components/ui/textarea'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import type { BuilderState } from '@/lib/types'

export function StepSource({
  value,
  onChange,
  building,
  buildLog,
  debugLog,
  onDebugLogChange,
  onBuild,
  advanced,
}: {
  value: BuilderState
  onChange: (patch: Partial<BuilderState>) => void
  building: boolean
  buildLog: string[]
  debugLog: boolean
  onDebugLogChange: (v: boolean) => void
  onBuild: () => void
  advanced: boolean
}) {
  // 日志区随输出自动滚动到底部，保证实时输出时始终能看到最新内容。
  const logRef = useRef<HTMLPreElement>(null)
  useEffect(() => {
    const el = logRef.current
    if (el) el.scrollTop = el.scrollHeight
  }, [buildLog])

  return (
    <div className="grid gap-5">
      {advanced && (
        <Card>
          <CardHeader>
            <CardTitle>APT 依赖</CardTitle>
            <CardDescription>以空格或换行分隔。构建依赖安装到构建环境，运行时依赖安装到运行环境。</CardDescription>
          </CardHeader>
          <CardContent className="grid gap-5 sm:grid-cols-2">
            <div className="flex flex-col gap-1">
              <Label>build_depends</Label>
              <Textarea
                className="min-h-24 flex-1 font-mono text-xs"
                data-field="aptBuildDepends"
                value={value.aptBuildDepends}
                placeholder={'qt6-base-dev\ncmake ninja-build'}
                onChange={(e) => onChange({ aptBuildDepends: e.target.value })}
              />
            </div>
            <div className="flex flex-col gap-1">
            <Label>depends</Label>
            <Textarea
              className="min-h-24 flex-1 font-mono text-xs"
              data-field="aptDepends"
              value={value.aptDepends}
              placeholder={'qt6-base\nlibssl3'}
              onChange={(e) => onChange({ aptDepends: e.target.value })}
            />
          </div>
        </CardContent>
      </Card>
      )}

      <Card>
        <CardHeader>
          <CardTitle>脚本</CardTitle>
          <CardDescription>build 与 install 两部分最终会合并进同一条 build 脚本。</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-5 sm:grid-cols-2">
          <div className="flex flex-col gap-1">
            <Label>build</Label>
            <Textarea
              className="min-h-40 flex-1 font-mono text-xs"
              data-field="buildScript"
              value={value.buildScript}
              placeholder={'cmake -B build -DCMAKE_INSTALL_PREFIX=$PREFIX\ncmake --build build\ncmake --install build'}
              onChange={(e) => onChange({ buildScript: e.target.value })}
            />
          </div>
          <div className="flex flex-col gap-1">
            <Label>install</Label>
            <Textarea
              className="min-h-40 flex-1 font-mono text-xs"
              data-field="installScript"
              value={value.installScript}
              placeholder={'可选：安装阶段脚本（会拼接到 build 末尾）'}
              onChange={(e) => onChange({ installScript: e.target.value })}
            />
          </div>
        </CardContent>
      </Card>

      <div className="flex flex-wrap items-center gap-4">
        <Button size="lg" onClick={onBuild} disabled={building}>
          <Hammer /> {building ? '构建中…' : '构建'}
        </Button>
        <label className="flex items-center gap-2 text-sm">
          <Switch checked={debugLog} onCheckedChange={onDebugLogChange} size="sm" />
          <span className="text-foreground">开启调试模式</span>
          <span className="text-muted-foreground">
            （勾选后注入调试环境变量 LINYAPS_BACKTRACE=true 与 LINYAPS_LOG_LEVEL=DEBUG）
          </span>
        </label>
      </div>

      {buildLog.length > 0 && (
        <Alert>
          <AlertTitle>构建输出</AlertTitle>
          <AlertDescription>
            <pre
              ref={logRef}
              className="mt-2 max-h-96 overflow-y-auto overflow-x-hidden whitespace-pre-wrap break-words rounded-lg bg-muted p-3 font-mono text-xs"
              style={{ overflowWrap: 'anywhere', wordBreak: 'break-word' }}
            >
              {buildLog.join('\n')}
            </pre>
          </AlertDescription>
        </Alert>
      )}
    </div>
  )
}
