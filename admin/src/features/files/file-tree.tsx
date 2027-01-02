import { useState } from 'react'
import {
  ChevronRight,
  File,
  FileCode2,
  FileText,
  Folder,
  FolderOpen,
  Link2,
  RefreshCw,
} from 'lucide-react'
import { Button } from '@/components/ui/button'
import { useUI } from '@/ui'
import type { FileLocation } from './workspace-files'
import { sortedEntries, useFolder, type Entry, type Offsets } from './workspace-files'

export function FileIcon({ entry, open = false }: { entry: Entry; open?: boolean }) {
  if (entry.is_link) return <Link2 className="size-4 text-muted-foreground" />
  if (entry.is_dir) {
    const Icon = open ? FolderOpen : Folder
    return <Icon className="size-4.5 fill-amber-300/60 text-amber-600 dark:text-amber-400" />
  }
  if (
    /\.(?:go|py|sh|lua|rb|css|html|jsx?|tsx?|rs|java|cpp|c|h|json|ya?ml|toml|xml)$/i.test(
      entry.name
    )
  )
    return <FileCode2 className="size-4 text-primary" />
  if (/\.(?:md|txt|tex|csv|log)$/i.test(entry.name))
    return <FileText className="size-4 text-sky-600 dark:text-sky-400" />
  return <File className="size-4 text-muted-foreground" />
}

interface Props {
  workspace: FileLocation
  selected: string
  select: (entry: Entry) => void
  offsets: Offsets
  setOffset: (path: string, n: number) => void
}

export function FileTree(props: Props) {
  const { t } = useUI()
  const [open, setOpen] = useState(() => {
    const set = new Set<string>()
    const parts = props.selected.split('/')
    for (let i = 1; i < parts.length; i++) set.add(parts.slice(0, i).join('/'))
    return set
  })
  function toggle(path: string) {
    setOpen((prev) => {
      const next = new Set(prev)
      if (next.has(path)) next.delete(path)
      else next.add(path)
      return next
    })
  }
  return (
    <nav aria-label={t('文件树', 'File tree')} className="flex h-full min-h-0 flex-col bg-muted/40">
      <div className="flex h-10 shrink-0 items-center justify-between px-3 text-xs font-semibold text-muted-foreground">
        {t('工作区文件', 'Workspace files')}
        <Button size="sm" variant="ghost" className="px-1.5" onClick={() => setOpen(new Set())}>
          {t('全部折叠', 'Collapse all')}
        </Button>
      </div>
      <div className="min-h-0 flex-1 overflow-auto px-1.5 pb-3">
        <Branch {...props} path="" depth={0} open={open} toggle={toggle} />
      </div>
    </nav>
  )
}

function Branch(
  props: Props & { path: string; depth: number; open: Set<string>; toggle: (path: string) => void }
) {
  const { path, depth, open, offsets, workspace, setOffset, selected, select, toggle } = props
  const { t } = useUI()
  const offset = offsets.get(path) ?? 0
  const folder = useFolder(workspace, path, offset)
  const entries = sortedEntries(folder.data?.entries)
  if (folder.error)
    return (
      <Button size="sm" variant="ghost" onClick={() => void folder.refetch()}>
        <RefreshCw />
        {t('重试', 'Retry')}
      </Button>
    )
  if (!entries.length)
    return (
      <div className="p-2 text-xs text-muted-foreground" style={{ paddingLeft: depth * 14 + 18 }}>
        {folder.isPending ? t('读取中…', 'Loading…') : t('空目录', 'Empty folder')}
      </div>
    )
  return (
    <>
      {entries.map((item) => {
        const expanded = item.is_dir && open.has(item.path)
        return (
          <div key={item.path} className="min-w-0">
            <Button
              size="sm"
              variant="ghost"
              disabled={item.is_link}
              title={item.path}
              aria-current={item.path === selected ? 'page' : undefined}
              aria-expanded={item.is_dir ? expanded : undefined}
              className="w-full justify-start gap-1.5 rounded-md pr-2 text-[0.8125rem] font-normal text-foreground hover:bg-muted aria-current:bg-primary/10 aria-current:font-medium aria-current:text-primary"
              style={{ paddingLeft: 6 + Math.min(depth, 8) * 14 }}
              onClick={() => (item.is_dir ? toggle(item.path) : select(item))}
            >
              {item.is_dir ? (
                <ChevronRight
                  className={
                    'size-3 text-muted-foreground transition-transform ' +
                    (expanded ? 'rotate-90' : '')
                  }
                />
              ) : (
                <span className="w-3 shrink-0" />
              )}
              <FileIcon entry={item} open={expanded} />
              <bdi className="truncate">{item.name}</bdi>
            </Button>
            {expanded && <Branch {...props} path={item.path} depth={depth + 1} />}
          </div>
        )
      })}
      {(offset > 0 || folder.data?.next) && (
        <div className="flex gap-1 pl-2">
          <Button
            size="sm"
            variant="ghost"
            disabled={!offset}
            onClick={() => setOffset(path, Math.max(0, offset - 100))}
          >
            {t('上一页', 'Previous')}
          </Button>
          <Button
            size="sm"
            variant="ghost"
            disabled={!folder.data?.next}
            onClick={() => setOffset(path, folder.data?.next ?? 0)}
          >
            {t('下一页', 'Next')}
          </Button>
        </div>
      )}
    </>
  )
}
