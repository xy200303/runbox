'use client'

import { useEffect, useRef, useState } from 'react'
import { Check, Copy } from 'lucide-react'

export function PullCommand({ tag, en }: { tag: string; en: boolean }) {
  const command = 'docker pull xy200303/runbox:' + tag
  const [status, setStatus] = useState<'ready' | 'copied' | 'select'>('ready')
  const text = useRef<HTMLElement>(null)
  const label = status === 'copied' ? (en ? 'Copied' : '已复制')
    : status === 'select' ? (en ? 'Select and copy' : '请手动复制')
    : (en ? 'Copy Docker command' : '复制 Docker 命令')

  useEffect(() => {
    if (status === 'ready') return
    const timer = window.setTimeout(() => setStatus('ready'), 2400)
    return () => window.clearTimeout(timer)
  }, [status])

  async function copy() {
    try {
      await navigator.clipboard.writeText(command)
      setStatus('copied')
    } catch {
      if (text.current) window.getSelection()?.selectAllChildren(text.current)
      setStatus('select')
    }
  }

  return (
    <div className="rb-command">
      <span aria-hidden="true">$</span>
      <code ref={text}>{command}</code>
      <button type="button" onClick={copy} title={label} aria-label={label}>
        {status === 'copied' ? <Check size={15} /> : <Copy size={15} />}
      </button>
      <span role="status" className={status === 'ready' ? 'sr-only' : 'rb-feedback'}>
        {status === 'ready' ? '' : label}
      </span>
    </div>
  )
}
