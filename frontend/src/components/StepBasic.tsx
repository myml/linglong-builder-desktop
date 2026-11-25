import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import type { BuilderState } from '@/lib/types'

export function StepBasic({
  value,
  onChange,
  advanced,
}: {
  value: BuilderState
  onChange: (patch: Partial<BuilderState>) => void
  advanced: boolean
}) {
  return (
    <div className="grid max-w-2xl gap-5">
      <div className="grid gap-1.5">
        <Label htmlFor="pkg-name">名称 *</Label>
        <Input
          id="pkg-name"
          data-field="name"
          value={value.name}
          placeholder="应用名称，如 demo"
          onChange={(e) => onChange({ name: e.target.value })}
        />
      </div>

      <div className="grid gap-1.5">
        <Label htmlFor="pkg-id">唯一 ID *</Label>
        <Input
          id="pkg-id"
          data-field="id"
          value={value.id}
          placeholder="org.example.demo"
          onChange={(e) => onChange({ id: e.target.value })}
        />
      </div>

      <div className="grid gap-1.5">
        <Label htmlFor="pkg-version">版本 *</Label>
        <Input
          id="pkg-version"
          data-field="version"
          value={value.version}
          placeholder="0.1.0"
          onChange={(e) => onChange({ version: e.target.value })}
        />
      </div>

      <div className="grid gap-1.5">
        <Label htmlFor="pkg-desc">描述</Label>
        <Textarea
          id="pkg-desc"
          data-field="description"
          value={value.description}
          className="min-h-20"
          placeholder="对应用的一句话描述"
          onChange={(e) => onChange({ description: e.target.value })}
        />
      </div>

      {advanced && (
        <div className="grid gap-1.5">
          <Label htmlFor="pkg-kind">包类型 kind</Label>
          <Select
            value={value.kind}
            onValueChange={(v) => onChange({ kind: v as BuilderState['kind'] })}
          >
            <SelectTrigger id="pkg-kind" data-field="kind" className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="app">app（应用）</SelectItem>
              <SelectItem value="runtime">runtime（运行时）</SelectItem>
            </SelectContent>
          </Select>
        </div>
      )}
    </div>
  )
}
