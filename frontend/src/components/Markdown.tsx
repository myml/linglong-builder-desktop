import { useMemo } from 'react'

/** 轻量 Markdown 渲染：支持 ##/### 标题、- 列表、``` 代码块、**粗体**、`行内代码`。 */
export function Markdown({ text }: { text: string }) {
  const blocks = useMemoMarkdown(text)
  return (
    <div className="flex flex-col gap-2">
      {blocks.map((b, i) => {
        switch (b.type) {
          case 'h2':
            return (
              <h2 key={i} className="mt-1 border-b pb-1 text-base font-semibold">
                {b.content}
              </h2>
            )
          case 'h3':
            return (
              <h3 key={i} className="text-sm font-semibold">
                {b.content}
              </h3>
            )
          case 'ul':
            return (
              <ul key={i} className="list-disc space-y-1 pl-5 text-sm leading-relaxed">
                {b.items.map((item, j) => (
                  <li key={j}>
                    <Inline text={item} />
                  </li>
                ))}
              </ul>
            )
          case 'code':
            return (
              <pre
                key={i}
                className="overflow-x-auto rounded-md bg-muted p-3 font-mono text-xs leading-relaxed whitespace-pre-wrap"
              >
                {b.content}
              </pre>
            )
          default:
            return (
              <p key={i} className="text-sm leading-relaxed">
                <Inline text={b.content} />
              </p>
            )
        }
      })}
    </div>
  )
}

type MdBlock =
  | { type: 'h2' | 'h3' | 'p' | 'code'; content: string }
  | { type: 'ul'; items: string[] }

function parseMarkdown(text: string): MdBlock[] {
  const blocks: MdBlock[] = []
  const lines = text.split('\n')
  let i = 0
  while (i < lines.length) {
    const raw = lines[i]
    const line = raw.trim()
    if (line === '') {
      i++
      continue
    }
    if (line.startsWith('```')) {
      const fence: string[] = []
      i++
      while (i < lines.length && !lines[i].trim().startsWith('```')) {
        fence.push(lines[i])
        i++
      }
      i++ // 跳过结束围栏
      blocks.push({ type: 'code', content: fence.join('\n') })
      continue
    }
    if (line.startsWith('## ')) {
      blocks.push({ type: 'h2', content: line.slice(3).trim() })
      i++
      continue
    }
    if (line.startsWith('### ')) {
      blocks.push({ type: 'h3', content: line.slice(4).trim() })
      i++
      continue
    }
    if (/^[-*]\s/.test(line) || /^\d+\.\s/.test(line)) {
      const items: string[] = []
      while (
        i < lines.length &&
        (/^[-*]\s/.test(lines[i].trim()) || /^\d+\.\s/.test(lines[i].trim()))
      ) {
        items.push(lines[i].trim().replace(/^[-*]\s/, '').replace(/^\d+\.\s/, ''))
        i++
      }
      blocks.push({ type: 'ul', items })
      continue
    }
    const para: string[] = []
    while (
      i < lines.length &&
      lines[i].trim() !== '' &&
      !lines[i].trim().startsWith('```') &&
      !/^#{1,3}\s/.test(lines[i].trim()) &&
      !/^[-*]\s/.test(lines[i].trim()) &&
      !/^\d+\.\s/.test(lines[i].trim())
    ) {
      para.push(lines[i])
      i++
    }
    blocks.push({ type: 'p', content: para.join(' ') })
  }
  return blocks
}

/** 解析 **粗体** 与 `行内代码`，其余原样输出。 */
function Inline({ text }: { text: string }) {
  const re = /(\*\*[^*]+\*\*|`[^`]+`)/g
  const nodes: React.ReactNode[] = []
  let last = 0
  let m: RegExpExecArray | null
  let k = 0
  while ((m = re.exec(text)) !== null) {
    if (m.index > last) nodes.push(text.slice(last, m.index))
    const token = m[0]
    if (token.startsWith('**')) {
      nodes.push(
        <strong key={k++} className="font-semibold">
          {token.slice(2, -2)}
        </strong>,
      )
    } else {
      nodes.push(
        <code key={k++} className="rounded bg-muted px-1 py-0.5 font-mono text-[0.85em]">
          {token.slice(1, -1)}
        </code>,
      )
    }
    last = m.index + token.length
  }
  if (last < text.length) nodes.push(text.slice(last))
  return <>{nodes}</>
}

function useMemoMarkdown(text: string): MdBlock[] {
  return useMemo(() => parseMarkdown(text), [text])
}
