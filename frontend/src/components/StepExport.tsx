import { useEffect, useRef } from 'react'
import { Download, Play, Loader2, Square } from 'lucide-react'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import {
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  CardDescription,
} from '@/components/ui/card'
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from '@/components/ui/tooltip'
import type { BuilderState } from '@/lib/types'

export function StepExport({
  value,
  onChange,
  onRun,
  onStop,
  onExport,
  running,
  exporting,
  runOnce,
  hasWailsBackend,
  exportLog,
  advanced,
}: {
  value: BuilderState
  onChange: (patch: Partial<BuilderState>) => void
  onRun: () => void
  onStop: () => void
  onExport: () => void
  running: boolean
  exporting: boolean
  runOnce: boolean
  hasWailsBackend: boolean
  exportLog: string[]
  advanced: boolean
}) {
  // 日志区随输出自动滚动到底部，保证实时输出时始终能看到最新内容。
  const logRef = useRef<HTMLPreElement>(null)
  useEffect(() => {
    const el = logRef.current
    if (el) el.scrollTop = el.scrollHeight
  }, [exportLog])

  return (
    <div className="grid gap-5">
      <Card>
        <CardHeader>
          <CardTitle>启动配置</CardTitle>
          <CardDescription>配置应用启动命令；切换到高级视图可配置启动环境变量与前置命令。</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-5 sm:grid-cols-2">
          {advanced && (
            <>
              <div className="flex flex-col gap-1">
                <Label>环境变量</Label>
                <Textarea
                  className="min-h-28 flex-1 font-mono text-xs"
                  data-field="envVars"
                  value={value.envVars}
                  placeholder={'# 启动的环境变量，每行一条\nKEY=VALUE'}
                  onChange={(e) => onChange({ envVars: e.target.value })}
                />
                <p className="text-xs text-muted-foreground">
                  启动环境变量，每行一条 KEY=VALUE；与前置命令合并为项目里的 profile 文件（构建时安装到 $PREFIX/etc）。
                </p>
          </div>
          <div className="flex flex-col gap-1">
            <Label>前置命令</Label>
            <Textarea
              className="min-h-28 flex-1 font-mono text-xs"
              data-field="preExec"
              value={value.preExec}
              placeholder={'# 启动前的预执行命令\nmkdir -p $HOME/.config/xxx'}
              onChange={(e) => onChange({ preExec: e.target.value })}
            />
            <p className="text-xs text-muted-foreground">
              启动前的预执行命令，每行一条；与环境变量合并为项目里的 profile 文件（构建时安装到 $PREFIX/etc）。
            </p>
          </div>
            </>
          )}
          <div className="grid gap-1 sm:col-span-2">
            <Label>exec 启动命令</Label>
            <Input
              data-field="exec"
              value={value.exec}
              placeholder="demo --flag"
              onChange={(e) => onChange({ exec: e.target.value })}
            />
          </div>
        </CardContent>
      </Card>

      <div className="flex items-center justify-between">
        <div className="flex items-center gap-2">
          <Button size="lg" variant="outline" onClick={onRun} disabled={running || exporting || !hasWailsBackend}>
            {running ? <Loader2 className="animate-spin" /> : <Play />}
            {running ? '运行中…' : '测试运行'}
          </Button>
          {running && (
            <Button size="lg" variant="ghost" onClick={onStop} disabled={!hasWailsBackend} title="结束当前运行（ll-builder run）">
              <Square />
              停止运行
            </Button>
          )}
        </div>
        <TooltipProvider>
          <Tooltip>
            <TooltipTrigger asChild>
              <Button
                size="lg"
                onClick={onExport}
                disabled={running || exporting || !hasWailsBackend || !runOnce}
              >
                {exporting ? <Loader2 className="animate-spin" /> : <Download />}
                {exporting ? '导出中…' : '导出'}
              </Button>
            </TooltipTrigger>
            <TooltipContent>
              {runOnce
                ? '已成功测试运行一次，可以导出'
                : '需先执行「测试运行」并成功后，才能导出'}
            </TooltipContent>
          </Tooltip>
        </TooltipProvider>
      </div>

      {exportLog.length > 0 && (
        <Alert>
          <AlertTitle>导出输出</AlertTitle>
          <AlertDescription>
            <pre
              ref={logRef}
              className="mt-2 max-h-96 overflow-y-auto overflow-x-hidden whitespace-pre-wrap break-words rounded-lg bg-muted p-3 font-mono text-xs"
              style={{ overflowWrap: 'anywhere', wordBreak: 'break-word' }}
            >
              {exportLog.join('\n')}
            </pre>
          </AlertDescription>
        </Alert>
      )}
    </div>
  )
}
