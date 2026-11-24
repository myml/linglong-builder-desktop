import { useEffect, useMemo, useState } from 'react'
import { ArrowLeft, Loader2, RefreshCw, Settings, Sparkles } from 'lucide-react'

import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { getAISettings, listAIModels, saveAISettings, testAIConnection } from '@/lib/backend'
import type { AISettings } from '@/lib/backend'

interface AiPanelProps {
  /** 返回上一个视图（向导或首页）。 */
  onBack: () => void
}

/**
 * AI 服务设置页：配置 OpenAI 兼容服务的 Base URL / 模型 / API Key。
 * 对话入口在项目右侧的 AI 助手侧边栏，这里只负责服务配置。
 */
export function AiPanel({ onBack }: AiPanelProps) {
  const [settings, setSettings] = useState<AISettings>({ baseURL: '', model: '', apiKeySet: false })
  const [apiKeyInput, setApiKeyInput] = useState('')
  const [settingsStatus, setSettingsStatus] = useState<{ ok: boolean; message: string } | null>(null)
  const [saving, setSaving] = useState(false)
  const [testing, setTesting] = useState(false)
  // 模型下拉：从 {base}/v1/models 拉取的服务端模型列表。
  const [models, setModels] = useState<string[]>([])
  const [loadingModels, setLoadingModels] = useState(false)
  const [modelsStatus, setModelsStatus] = useState<{ ok: boolean; message: string } | null>(null)
  // true 表示选择「自定义模型名」，此时模型字段显示为手输文本框。
  const [customModel, setCustomModel] = useState(false)

  useEffect(() => {
    getAISettings().then(setSettings).catch(() => {})
  }, [])

  // 请求 {base}/v1/models 拉取服务端模型列表填充下拉框。
  // 列表接口通常要求认证：未填 Key 时后端返回 401/403 提示，这里展示给用户
  // （引导先输入 API Key）；成功则提示模型数量。
  const loadModels = async (baseURL: string, apiKey: string) => {
    if (!baseURL.trim()) return
    setLoadingModels(true)
    try {
      const list = await listAIModels(baseURL, apiKey)
      setModels(list)
      setModelsStatus(
        list.length > 0
          ? { ok: true, message: `已加载 ${list.length} 个模型` }
          : { ok: false, message: '接口未返回模型，可点「自定义模型名」手动输入。' },
      )
    } catch (e) {
      setModelsStatus({ ok: false, message: e instanceof Error ? e.message : String(e) })
    } finally {
      setLoadingModels(false)
    }
  }

  // Base URL / API Key 变化后自动拉取模型列表（防抖 600ms）：
  // 填好 base_url 下拉就出菜单；列表接口要求认证时提示先填 Key，填上后自动重拉。
  useEffect(() => {
    const base = settings.baseURL.trim()
    if (!base) return
    let cancelled = false
    const t = setTimeout(async () => {
      try {
        const list = await listAIModels(base, apiKeyInput)
        if (cancelled) return
        setModels(list)
        setModelsStatus(
          list.length > 0
            ? { ok: true, message: `已加载 ${list.length} 个模型` }
            : { ok: false, message: '接口未返回模型，可点「自定义模型名」手动输入。' },
        )
      } catch (e) {
        if (!cancelled) {
          setModelsStatus({ ok: false, message: e instanceof Error ? e.message : String(e) })
        }
      } finally {
        if (!cancelled) setLoadingModels(false)
      }
    }, 600)
    return () => {
      cancelled = true
      clearTimeout(t)
    }
  }, [settings.baseURL, apiKeyInput])

  // 下拉选项：服务端列表 + 当前已填模型名（保证已保存的值可选）+ 自定义项。
  const modelOptions = useMemo(() => {
    const set = new Set(models)
    if (settings.model && !set.has(settings.model)) set.add(settings.model)
    return [...set]
  }, [models, settings.model])

  const handleModelSelect = (v: string) => {
    if (v === '__custom__') {
      setCustomModel(true)
      return
    }
    setCustomModel(false)
    setSettings((s) => ({ ...s, model: v }))
  }

  const handleSave = async () => {
    setSaving(true)
    setSettingsStatus(null)
    try {
      const s = await saveAISettings(settings.baseURL, apiKeyInput, settings.model)
      setSettings(s)
      setApiKeyInput('')
      setSettingsStatus({ ok: true, message: '已保存。' })
    } catch (e) {
      setSettingsStatus({ ok: false, message: e instanceof Error ? e.message : String(e) })
    } finally {
      setSaving(false)
    }
  }

  const handleTest = async () => {
    setTesting(true)
    setSettingsStatus(null)
    try {
      // 用输入框里的最新值先保存，再测试，保证测试的就是刚填的配置。
      const s = await saveAISettings(settings.baseURL, apiKeyInput, settings.model)
      setSettings(s)
      setApiKeyInput('')
      const r = await testAIConnection()
      setSettingsStatus({ ok: r.ok, message: r.message })
    } catch (e) {
      setSettingsStatus({ ok: false, message: e instanceof Error ? e.message : String(e) })
    } finally {
      setTesting(false)
    }
  }

  return (
    <div className="flex flex-col gap-6">
      <div className="flex items-center gap-3">
        <Button variant="outline" size="sm" onClick={onBack}>
          <ArrowLeft /> 返回
        </Button>
        <div className="flex items-center gap-2">
          <div className="flex size-9 items-center justify-center rounded-lg bg-primary text-primary-foreground">
            <Sparkles className="size-5" />
          </div>
          <div>
            <h2 className="font-heading text-lg font-semibold">AI 服务设置</h2>
            <p className="text-sm text-muted-foreground">
              先配置 AI 服务的 Base URL、模型与 API Key，配置后即可在打开的项目右侧 AI 助手里对话
            </p>
          </div>
        </div>
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2 text-base">
            <Settings className="size-4" /> AI 服务设置
          </CardTitle>
          <CardDescription className="flex flex-wrap gap-x-1">
            <span>当前：</span>
            {settings.baseURL ? (
              <span className="font-mono">{settings.baseURL}</span>
            ) : (
              <span className="text-destructive">未配置</span>
            )}
            <span>· 模型：</span>
            {settings.model ? (
              <span className="font-mono">{settings.model}</span>
            ) : (
              <span className="text-destructive">未选</span>
            )}
            <span>· API Key：</span>
            {settings.apiKeySet ? <span>已配置</span> : <span className="text-destructive">未配置</span>}
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          <div className="grid gap-4 md:grid-cols-2">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="ai-base-url">Base URL</Label>
              <Input
                id="ai-base-url"
                value={settings.baseURL}
                onChange={(e) => setSettings((s) => ({ ...s, baseURL: e.target.value }))}
                placeholder="https://api.deepseek.com"
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="ai-model">模型</Label>
              {customModel ? (
                <Input
                  id="ai-model"
                  value={settings.model}
                  onChange={(e) => setSettings((s) => ({ ...s, model: e.target.value }))}
                  placeholder="deepseek-chat"
                />
              ) : (
                <Select
                  value={settings.model}
                  onValueChange={handleModelSelect}
                  onOpenChange={(open) => {
                    // 点开下拉时若列表还是空的（比如刚填完 base_url），
                    // 立即触发一次拉取，用户不用先点「刷新模型列表」。
                    if (open && settings.baseURL.trim() && models.length === 0 && !loadingModels) {
                      loadModels(settings.baseURL, apiKeyInput)
                    }
                  }}
                >
                  <SelectTrigger id="ai-model" className="w-full">
                    <SelectValue placeholder="选择模型，或点「获取列表」加载" />
                  </SelectTrigger>
                  <SelectContent>
                    {modelOptions.length === 0 && (
                      <SelectItem value="__empty__" disabled>
                        {loadingModels ? '正在获取模型列表…' : '暂无模型列表：请先填好 Base URL 与 API Key'}
                      </SelectItem>
                    )}
                    {modelOptions.map((m) => (
                      <SelectItem key={m} value={m}>
                        {m}
                      </SelectItem>
                    ))}
                    <SelectItem value="__custom__">✏️ 自定义模型名…</SelectItem>
                  </SelectContent>
                </Select>
              )}
            </div>
          </div>
          <div className="flex items-center gap-2">
            <Button
              variant="outline"
              size="sm"
              onClick={() => loadModels(settings.baseURL, apiKeyInput)}
              disabled={loadingModels || !settings.baseURL.trim()}
              title="从该服务的 /v1/models 拉取可用模型（填好 Base URL 后会自动拉取）"
            >
              {loadingModels ? <Loader2 className="size-4 animate-spin" /> : <RefreshCw className="size-4" />}
              刷新模型列表
            </Button>
            {modelsStatus && (
              <span className={`text-xs ${modelsStatus.ok ? 'text-emerald-600' : 'text-destructive'}`}>
                {modelsStatus.message}
              </span>
            )}
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="ai-api-key">API Key</Label>
            <Input
              id="ai-api-key"
              type="password"
              value={apiKeyInput}
              onChange={(e) => setApiKeyInput(e.target.value)}
              placeholder={settings.apiKeySet ? '已配置（留空保持不变）' : 'sk-…（本地 Ollama 可留空）'}
              autoComplete="off"
            />
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Button onClick={handleSave} disabled={saving || testing}>
              {saving && <Loader2 className="animate-spin" />}
              保存设置
            </Button>
            <Button variant="outline" onClick={handleTest} disabled={saving || testing}>
              {testing && <Loader2 className="animate-spin" />}
              测试连接
            </Button>
            {settingsStatus && (
              <span className={`text-sm ${settingsStatus.ok ? 'text-emerald-600' : 'text-destructive'}`}>
                {settingsStatus.message}
              </span>
            )}
          </div>
        </CardContent>
      </Card>
    </div>
  )
}
