import { lazy, Suspense, useEffect, useRef, useState } from 'react'
import { FileTree } from './file-tree'
import { fileURL, type Entry, type Offsets } from './workspace-files'
import { PanelLeft, Save, FileCode2, Check, LockKeyhole } from 'lucide-react'
import { Dialog, DialogTitle, DialogContent, DialogDescription } from '@/components/ui/dialog'
import { Button } from '@/components/ui/button'
import { Confirm, short, bytes, useUI } from '@/ui'
import { ApiError, request } from '@/api'
import type { FileLocation } from './workspace-files'

const CodeEditor = lazy(() => import('./code-editor'))
const editorLimit = 1024 * 1024

interface Props {
  workspace: FileLocation
  file: Entry
  offsets: Offsets
  setOffset: (path: string, n: number) => void
  select: (next: Entry) => void
  writable: boolean
  close: () => void
}

export function FileEditor({
  workspace: w,
  file,
  writable,
  close,
  select,
  offsets,
  setOffset,
}: Props) {
  const { t, dark } = useUI()
  const url = fileURL(w, 'text', { path: file.path })
  const [tree, setTree] = useState<boolean>()
  const [initial, setInitial] = useState<string>()
  const [saved, setSaved] = useState<string>()
  const [draft, setDraft] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<number>()
  const [discard, setDiscard] = useState<Entry | 'close'>()
  const [hasSaved, setHasSaved] = useState(false)
  const saving = useRef(false)
  const changed = saved !== undefined && draft !== saved
  const size = new TextEncoder().encode(draft).byteLength
  const oversize = size > editorLimit
  const canSave = writable && changed && !busy && !oversize

  useEffect(() => {
    const controller = new AbortController()
    request<{ content: string }>(url, 'GET', undefined, undefined, controller.signal)
      .then(({ content }) => {
        if (controller.signal.aborted) return
        setInitial(content)
        setSaved(content)
        setDraft(content)
      })
      .catch((err) => {
        if (!controller.signal.aborted) setError(err instanceof ApiError ? err.status : 500)
      })
    return () => controller.abort()
  }, [url])

  useEffect(() => {
    if (!changed) return
    function warn(event: BeforeUnloadEvent) {
      event.preventDefault()
      event.returnValue = true
    }
    window.addEventListener('beforeunload', warn)
    return () => window.removeEventListener('beforeunload', warn)
  }, [changed])

  function switchTo(next: Entry | 'close') {
    if (next === 'close') {
      close()
      return
    }
    setSaved(undefined)
    setInitial(undefined)
    setError(undefined)
    setDraft('')
    setHasSaved(false)
    setTree(undefined)
    select(next)
  }
  function leave(next: Entry | 'close') {
    if (saving.current) return
    if (next !== 'close' && next.path === file.path) {
      setTree(undefined)
      return
    }
    if (changed) setDiscard(next)
    else switchTo(next)
  }

  async function save() {
    if (!canSave || saving.current) return
    saving.current = true
    setBusy(true)
    setError(undefined)
    try {
      await request(url, 'PUT', { content: draft })
      setSaved(draft)
      setHasSaved(true)
    } catch (e) {
      setError(e instanceof ApiError ? e.status : 500)
    } finally {
      saving.current = false
      setBusy(false)
    }
  }

  function problem(status: number) {
    switch (status) {
      case 413:
        return t(
          '文件超过 1 MiB 或工作区的写入上限。',
          'File exceeds 1 MiB or the workspace write limit.'
        )
      case 415:
        return t(
          '只能查看和编辑 UTF-8 文本，无法打开二进制文件。',
          'Only UTF-8 text files can be opened. Binary data is unsupported.'
        )
      case 403:
        return t('没有操作权限。请检查令牌和文件权限。', 'Check token and file permissions.')
      case 404:
        return t('找不到文件，请返回目录刷新。', 'File missing. Return to the folder and refresh.')
      case 400:
        return t('请选择工作区中的普通文件。', 'Select a regular file in the workspace.')
      default:
        return t(
          '无法确认操作结果，请检查工作区所在节点和网络连接。',
          'Operation unconfirmed. Check the workspace node and connection.'
        )
    }
  }

  const loading = (
    <div role="status" className="grid h-40 place-items-center text-muted-foreground">
      {t('正在打开文件…', 'Opening file…')}
    </div>
  )
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !discard) leave('close')
      }}
    >
      <DialogContent
        className="w-[min(86rem,96vw)] grid-cols-[minmax(0,1fr)] gap-0 overflow-hidden p-0"
        onKeyDownCapture={(event) => {
          if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 's') {
            event.preventDefault()
            event.stopPropagation()
            if (!discard) void save()
          }
        }}
      >
        <header className="flex min-w-0 items-center gap-3 border-0 border-b border-solid border-border px-4 py-3">
          <Button
            size="sm"
            variant="ghost"
            aria-label={t('切换文件树', 'Toggle file tree')}
            onClick={() => setTree(!(tree ?? window.matchMedia('(min-width:768px)').matches))}
          >
            <PanelLeft />
          </Button>
          <div className="min-w-0 flex-1">
            <DialogTitle className="flex items-center gap-2">
              <FileCode2 className="size-5 shrink-0 text-primary" />
              <bdi className="truncate">{file.name}</bdi>
            </DialogTitle>
            <DialogDescription className="mt-1 truncate text-xs">
              {w.shared ? w.group : short(w.identity_hash)} · <bdi>{file.path}</bdi>
            </DialogDescription>
          </div>
          <Button variant="outline" size="sm" disabled={busy} onClick={() => leave('close')}>
            {t('返回目录', 'Back to folder')}
          </Button>
        </header>
        <div className="relative flex h-[min(64dvh,48rem)] min-w-0">
          <aside
            className={
              'absolute inset-y-0 left-0 z-10 w-[min(18rem,85%)] shrink-0 border-0 border-r border-solid border-border bg-popover md:static md:w-60 lg:w-[17rem] ' +
              (tree === undefined ? 'hidden md:block' : tree ? 'block' : 'hidden')
            }
          >
            <FileTree
              workspace={w}
              selected={file.path}
              offsets={offsets}
              setOffset={setOffset}
              select={leave}
            />
          </aside>
          <div className="flex min-w-0 flex-1 flex-col overflow-hidden">
            {(error || oversize) && (
              <div
                role="alert"
                className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive"
              >
                {problem(oversize ? 413 : error!)}{' '}
                {changed && t('当前修改仍在编辑器中。', 'Your changes remain in the editor.')}
              </div>
            )}
            {initial !== undefined ? (
              <Suspense fallback={loading}>
                <CodeEditor
                  name={file.name}
                  value={initial}
                  change={setDraft}
                  readOnly={!writable || busy}
                  dark={dark}
                />
              </Suspense>
            ) : (
              !error && loading
            )}
          </div>
        </div>
        <footer className="flex flex-wrap items-center justify-end gap-2 border-0 border-t border-solid border-border px-4 py-3">
          {initial !== undefined && (
            <div
              className="mr-auto flex flex-wrap items-center gap-2 text-xs text-muted-foreground"
              role="status"
            >
              <span>UTF-8 · {bytes(size)}</span>
              {writable && changed && (
                <span className="hidden sm:inline">
                  {t('保存会覆盖原文件', 'Saving replaces this file')}
                </span>
              )}
              {!writable ? (
                <>
                  <LockKeyhole className="size-3.5" />
                  {t('只读', 'Read only')}
                </>
              ) : changed ? (
                <span className="text-warning">{t('有未保存的修改', 'Unsaved changes')}</span>
              ) : hasSaved ? (
                <span className="inline-flex items-center gap-1 text-success">
                  <Check className="size-4" />
                  {t('已保存', 'Saved')}
                </span>
              ) : (
                t('保存会覆盖原文件', 'Saving replaces this file')
              )}
            </div>
          )}
          <Button variant="outline" disabled={busy} onClick={() => leave('close')}>
            {t('关闭', 'Close')}
          </Button>
          {initial !== undefined && writable && (
            <Button
              disabled={!canSave}
              onClick={() => void save()}
              aria-keyshortcuts="Control+s Meta+s"
            >
              <Save />
              {busy ? t('保存中…', 'Saving…') : t('保存文件', 'Save file')}
            </Button>
          )}
        </footer>
        {discard && (
          <Confirm
            title={t('放弃修改', 'Discard changes')}
            body={t('关闭后，未保存的修改将丢失。', 'Unsaved changes will be lost.')}
            close={() => setDiscard(undefined)}
            action={async () => {
              switchTo(discard)
            }}
          />
        )}
      </DialogContent>
    </Dialog>
  )
}
