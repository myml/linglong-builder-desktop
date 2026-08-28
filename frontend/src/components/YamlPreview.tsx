import { useMemo, useState } from 'react'
import { Download, Copy, Check } from 'lucide-react'

import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  CardDescription,
} from '@/components/ui/card'
import { generateYaml } from '@/lib/generate'
import type { BuilderState } from '@/lib/types'

/** 全屏 linglong.yaml 预览视图，由全局切换按钮进入。 */
export function YamlPreview({ value }: { value: BuilderState }) {
  const yaml = useMemo(() => generateYaml(value), [value])
  const [copied, setCopied] = useState(false)

  const doCopy = async () => {
    try {
      await navigator.clipboard.writeText(yaml)
      setCopied(true)
      setTimeout(() => setCopied(false), 2000)
    } catch {
      // 剪贴板不可用时静默忽略
    }
  }

  const doDownload = () => {
    const blob = new Blob([yaml], { type: 'application/yaml;charset=utf-8' })
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = 'linglong.yaml'
    document.body.appendChild(a)
    a.click()
    document.body.removeChild(a)
    URL.revokeObjectURL(url)
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>linglong.yaml 预览</CardTitle>
        <CardDescription>根据当前配置实时生成的构建清单。</CardDescription>
      </CardHeader>
      <CardContent className="relative">
        <div className="absolute right-5 top-5 z-10 flex gap-2">
          <Button variant="outline" size="sm" onClick={doCopy}>
            {copied ? <Check /> : <Copy />} {copied ? '已复制' : '复制'}
          </Button>
          <Button size="sm" onClick={doDownload}>
            <Download /> 下载
          </Button>
        </div>
        <pre
          className="max-h-[70vh] overflow-auto overflow-x-hidden whitespace-pre-wrap break-words rounded-lg bg-muted p-4 pr-40 font-mono text-xs leading-5"
          style={{ overflowWrap: 'anywhere', wordBreak: 'break-word' }}
        >
          {yaml}
        </pre>
      </CardContent>
    </Card>
  )
}