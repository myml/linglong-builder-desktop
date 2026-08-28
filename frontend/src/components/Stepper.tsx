import { Check } from 'lucide-react'

import { cn } from '@/lib/utils'

export interface StepDef {
  id: string
  title: string
}

// 模板选择不在向导内：新建项目时在单独的「新建项目」页完成（选择模板 + 项目名），
// 打开现有项目则直接用已有 linglong.yaml 填充，因此向导从「基础信息」开始。
const STEPS: StepDef[] = [
  { id: 'basic', title: '基础信息' },
  { id: 'buildenv', title: '构建环境' },
  { id: 'source', title: '构建' },
  { id: 'export', title: '导出' },
]

function StepMark({ index, state }: { index: number; state: 'done' | 'current' | 'todo' }) {
  return (
    <span
      className={cn(
        'flex size-7 shrink-0 items-center justify-center rounded-full border text-xs font-medium transition-colors',
        state === 'done' && 'border-primary bg-primary text-primary-foreground',
        state === 'current' && 'border-primary bg-background text-primary ring-3 ring-primary/20',
        state === 'todo' && 'border-border text-muted-foreground',
      )}
    >
      {state === 'done' ? <Check className="size-3.5" /> : index + 1}
    </span>
  )
}

export function StepIndicator({ current }: { current: number }) {
  return (
    <ol className="flex w-full items-center gap-3 sm:gap-4" aria-label="构建步骤">
      {STEPS.map((step, i) => {
        const state = i < current ? 'done' : i === current ? 'current' : 'todo'
        return (
          <li key={step.id} className="flex flex-1 items-center gap-3 sm:gap-4 last:flex-none">
            <div className="flex min-w-0 items-center gap-2">
              <StepMark index={i} state={state} />
              <span
                className={cn(
                  'hidden text-sm font-medium sm:block',
                  state === 'todo' ? 'text-muted-foreground' : 'text-foreground',
                )}
              >
                {step.title}
              </span>
            </div>
            {i < STEPS.length - 1 && (
              <div
                className={cn(
                  'h-px flex-1 min-w-4',
                  i < current ? 'bg-primary' : 'bg-border',
                )}
              />
            )}
          </li>
        )
      })}
    </ol>
  )
}

export { STEPS }