'use client'

import { useEffect, useRef, useState } from 'react'
import { Check, Copy } from 'lucide-react'

export function PullCommand({ tag, en }: { tag: string; en: boolean }) {
  const [mode, setMode] = useState<'gitee' | 'github' | 'docker'>(en ? 'github' : 'gitee')
  const command = mode === 'gitee'
    ? 'curl -fL --progress-bar https://gitee.com/xiaoyun2003/runbox/raw/main/deploy/install.sh -o install.sh && sudo sh install.sh'
    : mode === 'github'
      ? 'curl -fL --progress-bar https://raw.githubusercontent.com/xy200303/runbox/main/deploy/install.sh -o install.sh && sudo sh install.sh'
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
      <div style={{ display: 'flex', gap: '0.5rem', marginBottom: '0.45rem', fontSize: '0.82rem', flexWrap: 'wrap' }}>
        <button
          type="button"
          onClick={() => { setMode('gitee'); setStatus('ready') }}
          style={{ opacity: mode === 'gitee' ? 1 : 0.55, fontWeight: mode === 'gitee' ? 600 : 400 }}
        >
          {en ? 'China Mirror (Gitee)' : 'Linux 一键安装（国内 Gitee 源）'}
        </button>
        <span aria-hidden="true" style={{ opacity: 0.35 }}>·</span>
        <button
          type="button"
          onClick={() => { setMode('github'); setStatus('ready') }}
          style={{ opacity: mode === 'github' ? 1 : 0.55, fontWeight: mode === 'github' ? 600 : 400 }}
        >
          {en ? 'Linux Host (GitHub)' : '海外 GitHub 源'}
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
