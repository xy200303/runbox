'use client'

import { useEffect, useRef, useState } from 'react'
import { Check, Copy } from 'lucide-react'

export function PullCommand({ tag, en }: { tag: string; en: boolean }) {
  const [mode, setMode] = useState<'host' | 'docker'>('host')
  const command = mode === 'host'
    ? 'curl -fsSL https://raw.githubusercontent.com/xy200303/runbox/main/deploy/install.sh | sudo sh'
    : 'docker pull xy200303/runbox:' + tag
  const [status, setStatus] = useState<'ready' | 'copied' | 'select'>('ready')
  const text = useRef<HTMLElement>(null)
  const label = status === 'copied' ? (en ? 'Copied' : '已复制')
    : status === 'select' ? (en ? 'Select and copy' : '请手动复制')
    : (en ? 'Copy install command' : '复制安装命令')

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
    <div>
      <div style={{ display: 'flex', gap: '0.5rem', marginBottom: '0.45rem', fontSize: '0.82rem' }}>
        <button
          type="button"
          onClick={() => { setMode('host'); setStatus('ready') }}
          style={{ opacity: mode === 'host' ? 1 : 0.55, fontWeight: mode === 'host' ? 600 : 400 }}
        >
          {en ? 'Linux Host (Wizard)' : 'Linux 宿主机一键安装'}
        </button>
        <span aria-hidden="true" style={{ opacity: 0.35 }}>·</span>
        <button
          type="button"
          onClick={() => { setMode('docker'); setStatus('ready') }}
          style={{ opacity: mode === 'docker' ? 1 : 0.55, fontWeight: mode === 'docker' ? 600 : 400 }}
        >
          Docker
        </button>
      </div>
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
    </div>
  )
}
