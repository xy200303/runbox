import { useState } from 'react'
import { ArrowDown, ArrowUp, ArrowUpDown, Download, Pencil, Trash2 } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { FileIcon } from './file-tree'
import { useUI, bytes, date } from '@/ui'
import type { Entry } from './workspace-files'

type Sort = 'name' | 'size' | 'modified'
type Action = (entry: Entry) => void
interface Props {
  rows: Entry[]
  writable: boolean
  canSelect: boolean
  busy: boolean
  selected: string[]
  select: (paths: string[]) => void
  open: Action
  rename: Action
  remove: Action
  downloadFile: Action
}

export function FileTable({
  rows: items,
  writable,
  canSelect,
  busy,
  selected,
  select,
  open,
  rename,
  remove,
  downloadFile,
}: Props) {
  const { t } = useUI()
  const [sort, setSort] = useState<Sort>('name')
  const [reverse, setReverse] = useState(false)
  const rows = [...items].sort((a, b) => {
    const order =
      sort === 'size'
        ? a.size - b.size
        : sort === 'modified'
          ? Date.parse(a.modified) - Date.parse(b.modified)
          : a.name.localeCompare(b.name, undefined, { numeric: true })
    return Number(b.is_dir) - Number(a.is_dir) || (reverse ? -order : order)
  })
  const choices = rows.filter((row) => !row.is_link).map((row) => row.path)
  function header(key: Sort, name: string, cls: string) {
    const Icon = key !== sort ? ArrowUpDown : reverse ? ArrowDown : ArrowUp
    return (
      <th
        className={cls}
        aria-sort={sort === key ? (reverse ? 'descending' : 'ascending') : 'none'}
      >
        <Button
          variant="ghost"
          size="sm"
          className="gap-1 px-0 text-[0.8125rem] hover:bg-transparent"
          onClick={() => {
            setSort(key)
            setReverse(sort === key && !reverse)
          }}
        >
          {name}
          <Icon className={key === sort ? 'size-3 text-primary' : 'size-3 opacity-50'} />
        </Button>
      </th>
    )
  }
  return (
    <table className="w-full border-collapse text-left text-[0.8125rem]">
      <thead className="bg-(--table-heading) text-muted-foreground [&_th]:h-10 [&_th]:font-medium [&_th:first-child]:rounded-l-md [&_th:last-child]:rounded-r-md">
        <tr>
          {canSelect && (
            <th className="w-11 text-center">
              <Checkbox
                aria-label={t('全选本页', 'Select page')}
                checked={choices.length > 0 && selected.length === choices.length}
                indeterminate={selected.length > 0 && selected.length !== choices.length}
                disabled={busy || !choices.length}
                onCheckedChange={(checked) => {
                  select(checked ? choices : [])
                }}
              />
            </th>
          )}
          {header('name', t('文件名', 'Name'), 'pl-3')}
          {header('size', t('大小', 'Size'), 'hidden w-24 sm:table-cell')}
          {header('modified', t('修改时间', 'Modified'), 'hidden w-40 lg:table-cell')}
          <th className="pr-4 text-right">{t('操作', 'Actions')}</th>
        </tr>
      </thead>
      <tbody>
        {rows.map((entry) => {
          const checked = selected.includes(entry.path)
          const choose = () => open(entry)
          return (
            <tr
              key={entry.path}
              data-selected={checked}
              className="border-0 border-b border-solid border-border/80 transition-colors last:border-0 hover:bg-(--row-hover) data-[selected=true]:bg-selection"
            >
              {canSelect && (
                <td className="text-center">
                  <Checkbox
                    aria-label={t('选择 ', 'Select ') + entry.name}
                    checked={checked}
                    disabled={busy || entry.is_link}
                    onCheckedChange={(value) => {
                      select(
                        value ? [...selected, entry.path] : selected.filter((s) => s !== entry.path)
                      )
                    }}
                  />
                </td>
              )}
              <td className="h-12 py-0.5 pr-2 pl-3">
                <Button
                  variant="link"
                  size="link"
                  disabled={entry.is_link || busy}
                  onClick={choose}
                  title={entry.name}
                  className="max-w-full justify-start gap-2.5 text-left text-[0.8125rem] font-medium break-all text-foreground hover:text-primary"
                >
                  <FileIcon entry={entry} />
                  <bdi>{entry.name}</bdi>
                  {entry.mounted && (
                    <span className="shrink-0 rounded-md bg-muted px-1.5 py-0.5 text-xs text-muted-foreground">
                      {entry.readonly
                        ? t('共享只读', 'Read only')
                        : t('含共享目录', 'Contains mounts')}
                    </span>
                  )}
                </Button>
              </td>
              <td className="hidden text-muted-foreground tabular-nums sm:table-cell">
                {entry.is_dir || entry.is_link ? '—' : bytes(entry.size)}
              </td>
              <td className="hidden text-muted-foreground tabular-nums lg:table-cell">
                {date(entry.modified)}
              </td>
              <td className="pr-2 text-right">
                {entry.is_link ? (
                  <span className="pr-2 text-xs text-muted-foreground">{t('链接', 'Link')}</span>
                ) : (
                  <div className="inline-flex items-center justify-end gap-1">
                    <Button
                      variant="link"
                      size="sm"
                      className="hidden px-1.5 sm:inline-flex"
                      disabled={busy}
                      onClick={choose}
                    >
                      {entry.is_dir ||
                      entry.size > 1024 * 1024 ||
                      /\.(bin|pdf|zip|gz|png|jpe?g|webp|gif|mp[34]|docx?|xlsx?|pptx?)$/i.test(
                        entry.name
                      )
                        ? t('打开', 'Open')
                        : writable && !entry.readonly
                          ? t('编辑', 'Edit')
                          : t('查看', 'View')}
                    </Button>
                    {!entry.is_dir && (
                      <Button
                        variant="ghost"
                        size="sm"
                        className="px-2"
                        disabled={busy}
                        title={t('下载', 'Download')}
                        aria-label={t('下载 ', 'Download ') + entry.name}
                        onClick={() => void downloadFile(entry)}
                      >
                        <Download className="size-3.5" />
                      </Button>
                    )}
                    {writable && !entry.mounted && (
                      <>
                        <Button
                          variant="ghost"
                          size="sm"
                          className="px-2"
                          disabled={busy}
                          title={t('重命名', 'Rename')}
                          aria-label={t('重命名', 'Rename') + ' ' + entry.name}
                          onClick={() => rename(entry)}
                        >
                          <Pencil className="size-3.5" />
                        </Button>
                        <Button
                          variant="ghost"
                          size="sm"
                          className="hidden px-2 hover:bg-destructive/10 hover:text-destructive sm:inline-flex"
                          disabled={busy}
                          title={t('删除', 'Delete')}
                          aria-label={t('删除 ', 'Delete ') + entry.name}
                          onClick={() => {
                            remove(entry)
                          }}
                        >
                          <Trash2 className="size-3.5" />
                        </Button>
                      </>
                    )}
                  </div>
                )}
              </td>
            </tr>
          )
        })}
      </tbody>
    </table>
  )
}
