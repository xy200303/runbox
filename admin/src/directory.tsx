import { useRef, useState } from 'react'
import {
  ArrowLeft,
  ArrowUp,
  ChevronRight,
  Copy,
  ClipboardPaste,
  Scissors,
  RefreshCw,
  Search,
  FolderPlus,
  FilePlus2,
  Upload,
  Trash2,
  X,
  FolderOpen,
  HardDrive,
  Check,
} from 'lucide-react'
import { toast } from 'sonner'
import { Button } from './components/ui/button'
import { Input } from './components/ui/input'
import { MountPanel } from './access/mount-panel'
import { FileEditor } from './file-editor'
import { FileTable } from './file-table'
import { refresh, ApiError } from './api'
import { useAuth, short, bytes, useUI, Confirm, Pending } from './ui'
import type { FileLocation } from './workspace-files'
import {
  fileURL,
  childPath,
  parentPath,
  download,
  operate,
  upload,
  useFolder,
  type Entry,
  type Outcome,
  type Operation,
  type Offsets,
} from './workspace-files'

type Clipboard = { action: 'move' | 'copy'; paths: string[] }
type Create = 'create' | 'mkdir' | 'rename' | 'extract'
export function DirectoryPage({
  workspace: w,
  close,
}: {
  workspace: FileLocation
  close: () => void
}) {
  const { t } = useUI()
  const canWrite = useAuth().can('files.write') || w.shared
  const [path, setPath] = useState('')
  const [offsets, setOffsets] = useState<Offsets>(new Map())
  const [file, setFile] = useState<Entry | null>(null)
  const [filter, setFilter] = useState('')
  const [selected, setSelected] = useState<string[]>([])
  const [clipboard, clip] = useState<Clipboard>()
  const [editing, edit] = useState<Create>()
  const [name, setName] = useState('')
  const [deleting, setDeleting] = useState(false)
  const [errors, setErrors] = useState<Outcome[]>([])
  const [busy, setBusy] = useState(false)
  const uploadInput = useRef<HTMLInputElement>(null)
  const offset = offsets.get(path) ?? 0
  const listing = useFolder(w, path, offset)
  // A pending folder can still be read-only. Wait for its first listing so
  // that a late, empty response cannot hide a newly uploaded file.
  const writable = !!canWrite && !!listing.data && !listing.error && !listing.data.readonly
  const all = listing.data?.entries ?? []
  const protectedSelection = all.some((e) => e.mounted && selected.includes(e.path))
  const rows = all.filter((item) => item.name.toLowerCase().includes(filter.toLowerCase()))
  const folders = rows.filter((e) => e.is_dir).length
  const files = rows.filter((e) => !e.is_dir && !e.is_link).length
  const parts = path ? path.split('/') : []
  const canPaste = clipboard && parentPath(clipboard.paths[0]) !== path
  const actionTitle = {
    create: t('新建文件', 'New file'),
    mkdir: t('新建文件夹', 'New folder'),
    extract: t('解压到新文件夹', 'Extract to a new folder'),
    rename: t('重命名', 'Rename'),
  }
  const validName = name.trim() !== '' && !['.', '..'].includes(name) && !/[\\/]/.test(name)
  const cacheKey = fileURL(w, 'files').split('?')[0]
  function setOffset(folder: string, n: number) {
    setOffsets((prev) => new Map(prev).set(folder, n))
  }
  function reset() {
    setFilter('')
    setSelected([])
    edit(undefined)
    setErrors([])
  }
  function open(next: string) {
    if (busy) return
    reset()
    setPath(next)
  }
  function changePage(n: number) {
    reset()
    setOffset(path, n)
  }
  function begin(action: Create, entry?: Entry) {
    edit(action)
    setName(entry?.name ?? '')
    setSelected(entry ? [entry.path] : [])
    setErrors([])
  }
  function stage(action: Clipboard['action'], paths: string[]) {
    clip({ action, paths })
    setSelected([])
    edit(undefined)
    setErrors([])
  }
  function reason(code?: string) {
    switch (code) {
      case 'exists':
        return t('目标已存在，未覆盖', 'Target exists. Nothing was overwritten.')
      case 'forbidden':
        return t('没有权限或文件含硬链接', 'Access denied or multiple hard links')
      case 'not_found':
        return t('文件或目录已不存在', 'File or folder no longer exists')
      case 'bad_request':
        return t('路径或文件类型不支持', 'Unsupported path or file type')
      case 'too_large':
        return t('超过当前资源策略允许的大小', 'File exceeds the current resource policy')
      case 'busy':
        return t('当前请求过多，请稍后重试', 'Too many requests. Try again shortly.')
      default:
        return t('未完成，请刷新核对', 'Incomplete. Refresh to check.')
    }
  }
  async function run(task: () => Promise<Outcome[]>, paste = false) {
    if (busy) return
    setBusy(true)
    setErrors([])
    try {
      const results = await task()
      const failed = results.filter((v) => v.error)
      const done = results.length - failed.length
      if (done) toast.success(t('已完成 ' + done + ' 项', done + ' completed'))
      if (paste && clipboard)
        clip(failed.length ? { ...clipboard, paths: failed.map((v) => v.path) } : undefined)
      setErrors(failed)
      if (!failed.length || !editing) {
        edit(undefined)
        setSelected([])
        setFilter('')
      }
      if (done) setOffset(path, 0)
    } catch (e) {
      toast.error(
        e instanceof ApiError && e.status === 409
          ? t(
              '目录已被挂载或目标已存在，请检查挂载规则和文件名。',
              'Check existing mounts and file names.'
            )
          : e instanceof ApiError && e.status === 400
            ? t(
                '请检查名称和目标目录。不能把目录放入自身。',
                'Check names and destination. A folder cannot contain itself.'
              )
            : t('未能确认操作结果，请刷新目录核对。', 'Operation not confirmed. Refresh to check.')
      )
    } finally {
      setBusy(false)
      void refresh(cacheKey)
    }
  }
  const [dragging, setDragging] = useState(false)
  function sendFiles(files: File[]) {
    if (!writable || busy) return
    edit(undefined)
    setSelected([])
    if (files.length)
      void run(async () => {
        const results: Outcome[] = []
        for (const f of files) {
          try {
            results.push(await upload(w, path, f))
          } catch {
            results.push({ path: childPath(path, f.name), error: 'failed' })
          }
        }
        return results
      })
  }
  function submit(op: Operation) {
    return run(() => operate(w, op), op.action === 'copy' || op.action === 'move')
  }
  async function downloadFile(entry: Entry) {
    try {
      await download(w, entry)
    } catch {
      toast.error(t('无法下载文件，请检查访问权限。', 'Cannot download file. Check permissions.'))
    }
  }

  return (
    <section
      className="relative grid min-w-0 grid-cols-1 gap-4"
      aria-label={t('文件管理', 'File manager')}
      onDragOver={(e) => {
        if (!e.dataTransfer.types.includes('Files')) return
        e.preventDefault()
        if (writable && !file && !busy && !deleting) setDragging(true)
      }}
      onDragLeave={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setDragging(false)
      }}
      onDrop={(e) => {
        e.preventDefault()
        setDragging(false)
        if (!file && !deleting) sendFiles(Array.from(e.dataTransfer.files))
      }}
    >
      {dragging && (
        <div className="pointer-events-none absolute inset-0 z-10 grid place-items-center rounded-2xl border-2 border-dashed border-primary bg-background/90 text-sm font-medium text-primary">
          {t('松开鼠标，上传到当前目录', 'Drop files here to upload')}
        </div>
      )}
      <header className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="m-0 flex items-center gap-2.5 text-2xl font-semibold tracking-tight">
            {w.shared ? t('共享目录', 'Shared files') : t('文件管理', 'File manager')}
            {(!canWrite || listing.data?.readonly) && (
              <span className="rounded-lg bg-muted px-2 py-1 text-xs text-muted-foreground">
                {t('只读', 'Read only')}
              </span>
            )}
          </h1>
          <div className="mt-1 flex flex-wrap items-center gap-2 text-[0.8125rem] text-muted-foreground">
            <span>
              {t('分组', 'Group')} {w.group || 'default'}
            </span>
            {w.shared ? (
              <span>
                {' '}
                ·{' '}
                {t(
                  '仅挂载的内容对分组内所有工作区可见',
                  'Only mounted content is visible in all group workspaces'
                )}
              </span>
            ) : (
              <>
                ·
                <span>
                  {t('命名空间', 'Namespace')} {w.namespace || t('默认', 'Default')}
                </span>
                ·
                <span>
                  {t('工作区', 'Workspace')} <code>{short(w.identity_hash)}</code>
                </span>
                {w.node_id && (
                  <span>
                    · {t('节点', 'Worker')} {short(w.node_id)}
                  </span>
                )}
              </>
            )}
          </div>
        </div>
        <Button variant="outline" disabled={busy} onClick={close}>
          <ArrowLeft />
          {w.shared ? t('返回分组', 'Back to groups') : t('返回工作区', 'Back to workspaces')}
        </Button>
      </header>
      {w.shared && <MountPanel group={w.group} folder={path} />}
      {listing.data?.readonly && (
        <p className="m-0 text-sm text-muted-foreground">
          {t(
            '此目录由分组共享。如需修改，请将文件复制到自己的目录。',
            'This group folder is read-only. Copy files to a private folder to edit them.'
          )}
        </p>
      )}

      <div
        className="min-w-0 rounded-2xl border border-solid border-border/85 bg-card p-4 shadow-[0_1px_3px_rgb(15_23_42/0.03)] md:p-5"
        aria-busy={busy}
      >
        <div className="mb-4 flex flex-wrap items-center gap-2">
          <Button
            variant="outline"
            size="icon"
            aria-label={t('上一级', 'Up one level')}
            title={t('上一级', 'Up one level')}
            disabled={!path || busy}
            onClick={() => open(parentPath(path))}
          >
            <ArrowUp />
          </Button>
          <nav
            aria-label={t('当前目录', 'Current folder')}
            className="flex min-h-9 min-w-0 flex-1 flex-wrap items-center gap-0.5 rounded-lg border border-solid border-border bg-muted/30 px-1"
          >
            {['', ...parts].map((v, i) => (
              <span className="inline-flex min-w-0 items-center" key={i}>
                {i > 0 && <ChevronRight className="size-3.5 shrink-0 text-muted-foreground" />}
                <Button
                  size="sm"
                  variant="ghost"
                  className="min-w-0 px-2 text-[0.8125rem] break-all text-primary aria-current:text-foreground"
                  aria-current={i === parts.length ? 'page' : undefined}
                  onClick={() => open(parts.slice(0, i).join('/'))}
                >
                  {i === 0 && <HardDrive />}
                  <bdi>{v || t('根目录', 'Root')}</bdi>
                </Button>
              </span>
            ))}
          </nav>
          <Button
            variant="outline"
            size="icon"
            aria-label={t('刷新目录', 'Refresh folder')}
            title={t('刷新目录', 'Refresh folder')}
            disabled={listing.isFetching || busy}
            onClick={() => {
              reset()
              void listing.refetch()
            }}
          >
            <RefreshCw className={listing.isFetching ? 'animate-spin' : ''} />
          </Button>
          <div className="relative w-full @2xl/content:w-56">
            <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted-foreground" />
            <Input
              type="search"
              aria-label={t('筛选本页文件', 'Filter this page')}
              placeholder={t('筛选本页文件', 'Filter this page')}
              className="pl-9"
              value={filter}
              disabled={busy}
              onChange={(e) => {
                setFilter(e.target.value)
                setSelected([])
                edit(undefined)
              }}
            />
          </div>
        </div>
        {!writable && canWrite && selected.length > 0 && (
          <div className="mb-4 flex items-center gap-2">
            <Button variant="outline" disabled={busy} onClick={() => stage('copy', selected)}>
              <Copy />
              {t('复制所选文件', 'Copy selection')}
            </Button>
          </div>
        )}
        {writable && (
          <div className="mb-4 flex flex-wrap items-center gap-2">
            <input
              type="file"
              multiple
              hidden
              ref={uploadInput}
              onChange={(e) => {
                const files = Array.from(e.target.files ?? [])
                e.target.value = ''
                sendFiles(files)
              }}
            />
            <Button disabled={busy} onClick={() => uploadInput.current?.click()}>
              <Upload />
              {t('上传', 'Upload')}
            </Button>
            <Button variant="outline" disabled={busy} onClick={() => begin('mkdir')}>
              <FolderPlus />
              {actionTitle.mkdir}
            </Button>
            <Button variant="outline" disabled={busy} onClick={() => begin('create')}>
              <FilePlus2 />
              {actionTitle.create}
            </Button>
            {selected.length > 0 && !editing ? (
              <div className="flex flex-wrap items-center gap-1.5">
                <span className="px-2 text-[0.8125rem] font-medium text-primary">
                  {t('已选 ' + selected.length + ' 项', selected.length + ' selected')}
                </span>
                {w.shared && selected.length === 1 && /\.zip$/i.test(selected[0]) && (
                  <Button
                    variant="outline"
                    disabled={busy}
                    onClick={() => {
                      edit('extract')
                      setName(selected[0].split('/').pop()!.slice(0, -4))
                    }}
                  >
                    {t('解压 ZIP', 'Extract ZIP')}
                  </Button>
                )}
                <Button variant="outline" disabled={busy} onClick={() => stage('copy', selected)}>
                  <Copy />
                  {t('复制', 'Copy')}
                </Button>
                <Button
                  variant="outline"
                  disabled={busy || protectedSelection}
                  onClick={() => stage('move', selected)}
                >
                  <Scissors />
                  {t('移动', 'Move')}
                </Button>
                <Button
                  variant="outline"
                  className="text-destructive hover:bg-destructive/5"
                  disabled={busy || protectedSelection}
                  onClick={() => setDeleting(true)}
                >
                  <Trash2 />
                  {t('删除', 'Delete')}
                </Button>
              </div>
            ) : (
              <span className="ml-auto text-xs text-muted-foreground">
                {t(
                  '可拖放上传，已有同名文件不会被覆盖',
                  'Drop files to upload · Existing files are kept'
                )}
              </span>
            )}
          </div>
        )}
        {clipboard && (
          <div className="mb-3 flex flex-wrap items-center gap-2 rounded-xl bg-accent px-3 py-2 text-[0.8125rem]">
            <ClipboardPaste className="size-4 text-primary" />
            <span className="min-w-0 flex-1 break-all">
              {clipboard.action === 'copy' ? t('待复制', 'Copy') : t('待移动', 'Move')} ·{' '}
              {clipboard.paths.length} {t('项，来自', 'items from')} /
              {parentPath(clipboard.paths[0])}{' '}
              {canPaste ? '' : t(' · 请选择其他目录', ' · Choose another folder')}
            </span>
            <Button
              size="sm"
              disabled={busy || !canPaste || !writable}
              onClick={() => void submit({ ...clipboard, destination: path })}
            >
              {t('粘贴到此处', 'Paste here')}
            </Button>
            <Button size="sm" variant="ghost" disabled={busy} onClick={() => clip(undefined)}>
              {t('取消', 'Cancel')}
            </Button>
          </div>
        )}
        {editing && (
          <form
            className="mb-3 flex flex-wrap items-center gap-2 rounded-xl bg-muted/70 p-3"
            onSubmit={(event) => {
              event.preventDefault()
              if (!validName || busy) return
              void submit(
                editing === 'extract'
                  ? { action: editing, paths: selected, destination: childPath(path, name) }
                  : editing === 'rename'
                    ? { action: 'rename', paths: selected, destination: name }
                    : { action: editing, paths: [childPath(path, name)] }
              )
            }}
          >
            <label htmlFor="entry-name" className="text-sm font-medium">
              {actionTitle[editing]}
            </label>
            <Input
              id="entry-name"
              autoFocus
              key={editing}
              className="min-w-32 flex-1 bg-card"
              value={name}
              maxLength={255}
              placeholder={t('请输入名称', 'Enter a name')}
              onChange={(e) => setName(e.target.value)}
            />
            <Button size="sm" type="submit" disabled={busy || !validName}>
              <Check />
              {t('确定', 'Confirm')}
            </Button>
            <Button
              size="sm"
              variant="ghost"
              disabled={busy}
              onClick={() => {
                edit(undefined)
                setSelected([])
              }}
            >
              {t('取消', 'Cancel')}
            </Button>
          </form>
        )}
        {errors.length > 0 && (
          <div
            role="alert"
            className="mb-3 flex max-h-36 items-start gap-2 overflow-auto rounded-xl bg-destructive/5 p-3 text-[0.8125rem] text-destructive"
          >
            <div className="min-w-0 flex-1 break-all">
              {errors.map((v) => (
                <div key={v.path}>
                  <bdi>{v.path}</bdi> · {reason(v.error)}
                </div>
              ))}
            </div>
            <Button
              variant="ghost"
              size="sm"
              aria-label={t('关闭提示', 'Dismiss')}
              onClick={() => setErrors([])}
            >
              <X />
            </Button>
          </div>
        )}
        {listing.error ? (
          <div role="alert" className="p-4 text-sm text-destructive">
            {t(
              '无法读取目录，请检查文件权限、目录和节点状态。',
              'Cannot read folder. Check permissions, folder and node status.'
            )}
          </div>
        ) : (
          <Pending loading={listing.isPending} error={null} />
        )}
        {listing.data && !listing.error && (
          <>
            <div className="min-h-72 overflow-x-auto rounded-xl border border-solid border-border/80">
              <FileTable
                rows={rows}
                writable={writable}
                canSelect={!!canWrite}
                busy={busy}
                selected={selected}
                select={(paths) => {
                  edit(undefined)
                  setSelected(paths)
                }}
                open={(entry) => (entry.is_dir ? open(entry.path) : setFile(entry))}
                rename={(entry) => begin('rename', entry)}
                remove={(entry) => {
                  edit(undefined)
                  setSelected([entry.path])
                  setDeleting(true)
                }}
                downloadFile={downloadFile}
              />
              {!rows.length && (
                <div className="flex flex-col items-center gap-3 px-4 py-16 text-sm text-muted-foreground">
                  <FolderOpen className="size-9 text-muted-foreground/60" />
                  {filter
                    ? t('本页没有匹配项', 'No matches on this page')
                    : offset
                      ? t(
                          '本页已无内容，请返回上一页。',
                          'No entries. Return to the previous page.'
                        )
                      : t('这个目录是空的', 'This folder is empty')}
                </div>
              )}
            </div>
            <footer className="mt-3 flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground">
              <span>
                {t('本页显示 ', 'Showing ')}
                {folders}
                {t(' 个文件夹、', folders === 1 ? ' folder, ' : ' folders, ')}
                {files}
                {t(' 个文件', files === 1 ? ' file' : ' files')} ·{' '}
                {bytes(rows.reduce((n, e) => n + (e.is_link || e.is_dir ? 0 : e.size), 0))}{' '}
                {t('（不含子目录）', 'excluding subfolders')}
              </span>
              {(offset > 0 || listing.data.next) && (
                <span className="flex gap-2">
                  <Button
                    variant="outline"
                    size="sm"
                    disabled={!offset || busy}
                    onClick={() => changePage(Math.max(0, offset - 100))}
                  >
                    {t('上一页', 'Previous')}
                  </Button>
                  <Button
                    variant="outline"
                    size="sm"
                    disabled={!listing.data.next || busy}
                    onClick={() => changePage(listing.data?.next ?? 0)}
                  >
                    {t('下一页', 'Next')}
                  </Button>
                </span>
              )}
            </footer>
          </>
        )}
        {deleting && (
          <Confirm
            title={t('确认删除', 'Confirm deletion')}
            body={
              <span className="grid gap-2">
                <span>
                  {t(
                    '将永久删除以下 ' + selected.length + ' 项及其所有内容，无法撤销。',
                    'Permanently delete these ' +
                      selected.length +
                      ' entries and their contents. This cannot be undone.'
                  )}
                </span>
                <span className="grid max-h-52 gap-1 overflow-auto break-all">
                  {selected.map((s) => (
                    <bdi key={s}>{s}</bdi>
                  ))}
                </span>
              </span>
            }
            action={() => submit({ action: 'delete', paths: selected })}
            close={() => setDeleting(false)}
          />
        )}
      </div>
      {file && (
        <FileEditor
          workspace={w}
          file={file}
          offsets={offsets}
          setOffset={setOffset}
          writable={!!canWrite && !file.readonly}
          select={(next) => {
            open(parentPath(next.path))
            setFile(next)
          }}
          close={() => {
            setFile(null)
            void refresh(cacheKey)
          }}
        />
      )}
    </section>
  )
}
