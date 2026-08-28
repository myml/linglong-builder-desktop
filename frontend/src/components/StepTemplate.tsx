import { Check } from 'lucide-react'

import { cn } from '@/lib/utils'
import type { TemplateDef } from '@/lib/templates'

export function StepTemplate({
  templates,
  value,
  onChange,
}: {
  templates: TemplateDef[]
  value: { template: string }
  onChange: (templateId: string) => void
}) {
  if (templates.length === 0) {
    return (
      <div className="rounded-xl border border-dashed px-4 py-8 text-center text-sm text-muted-foreground">
        暂无可用模板。请使用桌面版并确认 templates/ 目录下存在模板后重试。
      </div>
    )
  }

  return (
    <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
      {templates.map((t) => {
        const selected = t.id === value.template
        return (
          <button
            key={t.id}
            type="button"
            onClick={() => onChange(t.id)}
            aria-pressed={selected}
            className={cn(
              'group relative flex flex-col gap-2 rounded-xl border bg-card p-4 text-left transition-colors outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/40',
              selected ? 'border-primary ring-1 ring-primary/30' : 'border-border hover:bg-muted/40',
            )}
          >
            <span
              className={cn(
                'flex size-5 items-center justify-center rounded-full border transition-colors',
                selected ? 'border-primary bg-primary text-primary-foreground' : 'border-border',
              )}
            >
              {selected && <Check className="size-3" />}
            </span>
            <span className="font-medium">{t.label}</span>
            <span className="text-sm text-muted-foreground">{t.description}</span>
          </button>
        )
      })}
    </div>
  )
}
