import { useId, useMemo, useRef, useState, type CSSProperties, type ReactNode } from 'react'
import {
  flexRender,
  getCoreRowModel,
  getPaginationRowModel,
  useReactTable,
  type ColumnDef,
  type RowData,
  type RowSelectionState,
  type VisibilityState,
} from '@tanstack/react-table'
import {
  ChevronLeft,
  ChevronRight,
  ChevronsLeft,
  ChevronsRight,
  CircleAlert,
  Columns3,
  Copy,
  Download,
  Eye,
  Inbox,
  ListFilter,
  LoaderCircle,
  Maximize2,
  Minimize2,
  RefreshCw,
  X,
} from 'lucide-react'
import { toast } from 'sonner'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Select } from '@/components/ui/select'
import { Sheet, SheetClose, SheetContent, SheetTitle, SheetTrigger } from '@/components/ui/sheet'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { exportCsv, useUI } from '@/ui'

declare module '@tanstack/react-table' {
  // eslint-disable-next-line @typescript-eslint/no-unused-vars
  interface ColumnMeta<TData extends RowData, TValue> {
    align?: 'right'
  }
}

export function RecordId({
  label,
  value,
  full,
}: {
  label?: string
  value?: string
  full?: boolean
}) {
  const { t } = useUI()
  if (!value) return <span>—</span>
  async function copy(text: string) {
    try {
      await navigator.clipboard.writeText(text)
      toast.success(t('已复制', 'Copied'))
    } catch {
      toast.error(t('复制失败', 'Copy failed'))
    }
  }
  return (
    <span className="inline-flex max-w-full items-center gap-1">
      <code title={value} className={cn('min-w-0 font-mono text-[0.8125rem]', !full && 'truncate')}>
        {full || value.length <= 16 ? value : value.slice(0, 8) + '…' + value.slice(-4)}
      </code>
      <Button
        size="icon"
        variant="ghost"
        className="pointer-fine:size-7"
        title={label ? `${t('复制', 'Copy')} ${label}` : t('复制', 'Copy')}
        aria-label={label ? `${t('复制', 'Copy')} ${label}` : t('复制', 'Copy')}
        onClick={() => void copy(value)}
      >
        <Copy className="size-3.5" />
      </Button>
    </span>
  )
}

export function RecordDetails({ title, fields }: { title: string; fields: [string, ReactNode][] }) {
  const { t } = useUI()
  const [wide, setWide] = useState(false)
  return (
    <Sheet>
      <SheetTrigger
        render={<Button variant="link" size="link" className="gap-1 pointer-fine:min-h-8" />}
      >
        <Eye />
        {t('详情', 'Details')}
      </SheetTrigger>
      <SheetContent
        dir="rtl"
        className={cn(
          'max-w-full min-w-[min(22rem,100vw)] resize-x gap-0',
          wide ? 'w-[min(48rem,100vw)]' : 'w-[min(30rem,100vw)]'
        )}
      >
        <div
          dir="ltr"
          className="flex items-center gap-2 border-0 border-b border-solid border-border p-4 pl-6"
        >
          <SheetTitle className="m-0 flex-1 text-lg font-semibold">{title}</SheetTitle>
          <Button
            variant="ghost"
            size="icon"
            className="hidden md:inline-flex"
            aria-label={t('切换宽度', 'Resize panel')}
            aria-pressed={wide}
            onClick={() => setWide((v) => !v)}
          >
            {wide ? <Minimize2 /> : <Maximize2 />}
          </Button>
          <SheetClose
            render={<Button size="icon" variant="ghost" aria-label={t('关闭', 'Close')} />}
          >
            <X />
          </SheetClose>
        </div>
        <dl dir="ltr" className="m-0 grid gap-0 px-6 pb-6 tabular-nums">
          {fields.map(([name, value]) => (
            <div
              key={name}
              className="grid gap-2 border-0 border-b border-solid border-border py-3.5 sm:grid-cols-[36%_1fr] sm:items-center"
            >
              <dt className="text-[0.8125rem] text-muted-foreground">{name}</dt>
              <dd className="m-0 min-w-0 [overflow-wrap:anywhere]">{value ?? '—'}</dd>
            </div>
          ))}
        </dl>
      </SheetContent>
    </Sheet>
  )
}

interface DataTableProps<T extends object> {
  title: string
  headingLevel?: 'h1' | 'h2'
  description?: ReactNode
  data: T[]
  rowKey: keyof T & string
  columns: ColumnDef<T>[]
  actions?: ReactNode
  filters?: ReactNode
  emptyText?: string
  selectable?: boolean
  loading?: boolean
  error?: string | null
  onRefresh?: () => void
  exportFileName?: string
  exportRow?: (row: T) => Record<string, string | number>
  cursorPager?: ReactNode
  defaultPageSize?: number
}

export function DataTable<T extends object>({
  title,
  headingLevel = 'h1',
  description,
  data,
  rowKey,
  columns,
  actions,
  filters,
  emptyText,
  selectable = false,
  loading = false,
  error,
  onRefresh,
  exportFileName,
  exportRow,
  cursorPager,
  defaultPageSize = 20,
}: DataTableProps<T>) {
  const { t } = useUI()
  const pageSizeId = useId()
  const [columnVisibility, setColumnVisibility] = useState<VisibilityState>({})
  const [rowSelection, setRowSelection] = useState<RowSelectionState>({})
  const [density, setDensity] = useState('middle')
  const [pagination, setPagination] = useState({ pageIndex: 0, pageSize: defaultPageSize })
  const lastClickedIndexRef = useRef<number | null>(null)

  const selectionColumn = useMemo<ColumnDef<T>>(
    () => ({
      id: 'selection',
      size: 48,
      enableHiding: false,
      header: ({ table }) => (
        <Checkbox
          aria-label={t('全选当页', 'Select page')}
          disabled={loading || !table.getRowModel().rows.length}
          checked={table.getIsAllPageRowsSelected()}
          indeterminate={!table.getIsAllPageRowsSelected() && table.getIsSomePageRowsSelected()}
          onCheckedChange={(value) => table.toggleAllPageRowsSelected(value)}
        />
      ),
      cell: ({ row, table }) => (
        <Checkbox
          aria-label={t('选择记录', 'Select row')}
          disabled={loading}
          checked={row.getIsSelected()}
          onClick={(event) => {
            const currentRows = table.getRowModel().rows
            const currentIndex = currentRows.findIndex((item) => item.id === row.id)
            if (event.shiftKey && lastClickedIndexRef.current !== null && currentIndex !== -1) {
              event.preventDefault()
              const targetChecked = !row.getIsSelected()
              const [start, end] =
                currentIndex > lastClickedIndexRef.current
                  ? [lastClickedIndexRef.current, currentIndex]
                  : [currentIndex, lastClickedIndexRef.current]
              setRowSelection((prev) => {
                const patch: RowSelectionState = { ...prev }
                for (let idx = start; idx <= end; idx += 1) {
                  const item = currentRows[idx]
                  if (item) {
                    if (targetChecked) patch[item.id] = true
                    else delete patch[item.id]
                  }
                }
                return patch
              })
            }
            lastClickedIndexRef.current = currentIndex
          }}
          onCheckedChange={(value) => row.toggleSelected(value === true)}
        />
      ),
    }),
    [loading, t]
  )

  const tableColumns = useMemo(
    () => (selectable ? [selectionColumn, ...columns] : columns),
    [columns, selectable, selectionColumn]
  )

  const table = useReactTable({
    data,
    columns: tableColumns,
    state: { columnVisibility, pagination, rowSelection },
    enableRowSelection: selectable,
    onRowSelectionChange: setRowSelection,
    getRowId: (item) => String(item[rowKey]),
    getCoreRowModel: getCoreRowModel(),
    getPaginationRowModel: getPaginationRowModel(),
    manualPagination: cursorPager !== undefined,
    onColumnVisibilityChange: setColumnVisibility,
    onPaginationChange: setPagination,
  })

  const selected = table.getSelectedRowModel().rows.map((r) => r.original)
  const hideableColumns = table.getAllLeafColumns().filter((col) => col.getCanHide())
  const onlyOneVisible = hideableColumns.filter((col) => col.getIsVisible()).length <= 1
  const pageRows = table.getRowModel().rows
  const cellPadding = density === 'large' ? 'py-4' : density === 'small' ? 'py-1.5' : 'py-2.5'
  const HeadingTag = headingLevel

  function handleDownload() {
    if (!exportFileName) return
    const source = selected.length ? selected : data
    if (!source.length) return
    const records = source.map((row) =>
      exportRow
        ? exportRow(row)
        : Object.fromEntries(
            Object.entries(row as Record<string, unknown>).map(([k, v]) => [
              k,
              typeof v === 'object' ? JSON.stringify(v ?? '') : String(v ?? ''),
            ])
          )
    )
    const headers = Object.keys(records[0])
    exportCsv(
      exportFileName.endsWith('.csv') ? exportFileName : exportFileName + '.csv',
      headers,
      records.map((r) => headers.map((h) => r[h]))
    )
    toast.success(t('已导出 CSV', 'CSV exported'))
  }

  const totalPages = Math.max(1, table.getPageCount())
  const startPage = Math.max(0, Math.min(pagination.pageIndex - 2, totalPages - 5))

  return (
    <section
      aria-label={title}
      className="grid min-w-0 grid-cols-1 gap-4 rounded-2xl border border-solid border-border/85 bg-card p-4 text-card-foreground shadow-[0_1px_3px_rgb(15_23_42/0.03),0_1px_2px_rgb(15_23_42/0.02)] md:p-5"
    >
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="min-w-0">
          <HeadingTag className="m-0 text-lg font-semibold tracking-tight">{title}</HeadingTag>
          {description && (
            <div className="mt-1 text-[0.8125rem] leading-relaxed text-muted-foreground">
              {description}
            </div>
          )}
        </div>
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          {actions}
          <div className="flex flex-wrap items-center gap-1">
            {exportFileName && !error && (
              <Button
                variant="outline"
                className="mr-1 px-3 pointer-fine:min-h-9"
                disabled={loading || data.length === 0}
                onClick={handleDownload}
              >
                <Download />
                {selected.length
                  ? t(`导出所选 (${selected.length})`, `Export (${selected.length})`)
                  : t('导出', 'Export')}
              </Button>
            )}
            {onRefresh && (
              <Button
                size="icon"
                variant="ghost"
                className="pointer-fine:size-9"
                title={t('刷新列表', 'Refresh list')}
                aria-label={t('刷新列表', 'Refresh list')}
                disabled={loading}
                onClick={onRefresh}
              >
                <RefreshCw className={loading ? 'motion-safe:animate-spin' : ''} />
              </Button>
            )}
            <DropdownMenu>
              <DropdownMenuTrigger
                render={
                  <Button
                    size="icon"
                    variant="ghost"
                    className="pointer-fine:size-9"
                    title={t('表格行高', 'Row density')}
                    aria-label={t('表格行高', 'Row density')}
                  />
                }
              >
                <ListFilter />
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className="min-w-32">
                <DropdownMenuRadioGroup value={density} onValueChange={setDensity}>
                  <DropdownMenuRadioItem value="large">
                    {t('宽松', 'Spacious')}
                  </DropdownMenuRadioItem>
                  <DropdownMenuRadioItem value="middle">
                    {t('默认', 'Default')}
                  </DropdownMenuRadioItem>
                  <DropdownMenuRadioItem value="small">
                    {t('紧凑', 'Compact')}
                  </DropdownMenuRadioItem>
                </DropdownMenuRadioGroup>
              </DropdownMenuContent>
            </DropdownMenu>
            {hideableColumns.length > 1 && (
              <DropdownMenu>
                <DropdownMenuTrigger
                  render={
                    <Button
                      size="icon"
                      variant="ghost"
                      className="pointer-fine:size-9"
                      title={t('列显示设置', 'Column visibility')}
                      aria-label={t('列显示设置', 'Column visibility')}
                    />
                  }
                >
                  <Columns3 />
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end">
                  {hideableColumns.map((column) => (
                    <DropdownMenuCheckboxItem
                      key={column.id}
                      checked={column.getIsVisible()}
                      disabled={onlyOneVisible && column.getIsVisible()}
                      onCheckedChange={(show) => column.toggleVisibility(show)}
                    >
                      {String(column.columnDef.header)}
                    </DropdownMenuCheckboxItem>
                  ))}
                  <DropdownMenuItem
                    className="justify-center text-primary"
                    onClick={() => table.resetColumnVisibility()}
                  >
                    {t('重置列显示', 'Reset columns')}
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            )}
          </div>
        </div>
      </div>

      {filters}

      {selectable && selected.length > 0 && (
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-solid border-primary/20 bg-accent/45 px-3.5 py-2 text-sm">
          <span className="font-medium text-primary">
            {t(`已选 ${selected.length} 项`, `${selected.length} selected`)}
          </span>
          <Button
            variant="link"
            size="link"
            className="px-2 pointer-fine:min-h-7"
            onClick={() => table.resetRowSelection()}
          >
            {t('取消选择', 'Clear')}
          </Button>
        </div>
      )}

      {error ? (
        <div
          role="alert"
          className="flex flex-wrap items-center gap-3 rounded-xl bg-destructive/5 p-4 text-destructive"
        >
          <CircleAlert className="size-4 shrink-0" />
          <span className="flex-1 [overflow-wrap:anywhere]">{error}</span>
          {onRefresh && (
            <Button variant="outline" onClick={onRefresh} disabled={loading}>
              {t('重试', 'Retry')}
            </Button>
          )}
        </div>
      ) : (
        <>
          <div
            className="min-w-0 overflow-hidden rounded-xl border border-solid border-border/85"
            aria-busy={loading}
          >
            <Table aria-label={title}>
              <TableHeader>
                {table.getHeaderGroups().map((group) => (
                  <TableRow key={group.id}>
                    {group.headers.map((header) => (
                      <TableHead
                        key={header.id}
                        scope="col"
                        style={
                          header.getSize() !== 150
                            ? ({ width: header.getSize() } as CSSProperties)
                            : undefined
                        }
                        className={cn(
                          'px-3 py-2.5 leading-snug',
                          header.id === 'selection' && 'w-11 px-2 text-center',
                          header.column.columnDef.meta?.align === 'right' && 'text-right'
                        )}
                      >
                        {flexRender(header.column.columnDef.header, header.getContext())}
                      </TableHead>
                    ))}
                  </TableRow>
                ))}
              </TableHeader>
              {pageRows.length > 0 && (
                <TableBody>
                  {pageRows.map((row) => (
                    <TableRow
                      key={row.id}
                      data-state={row.getIsSelected() ? 'selected' : undefined}
                      className="data-[state=selected]:bg-accent/45"
                    >
                      {row.getVisibleCells().map((cell) => (
                        <TableCell
                          key={cell.id}
                          className={cn(
                            'px-3',
                            cellPadding,
                            cell.column.id === 'selection' && 'px-2 text-center',
                            cell.column.columnDef.meta?.align === 'right' &&
                              'text-right tabular-nums'
                          )}
                        >
                          {flexRender(cell.column.columnDef.cell, cell.getContext())}
                        </TableCell>
                      ))}
                    </TableRow>
                  ))}
                </TableBody>
              )}
            </Table>
            {!pageRows.length && (
              <div
                role="status"
                className="flex min-h-44 flex-col items-center justify-center gap-3 py-8 text-sm text-muted-foreground"
              >
                <span className="grid size-11 place-items-center rounded-full bg-muted/75 text-muted-foreground">
                  {loading ? (
                    <LoaderCircle className="size-5 text-primary motion-safe:animate-spin" />
                  ) : (
                    <Inbox className="size-5" />
                  )}
                </span>
                <span>
                  {loading ? t('加载中', 'Loading') : (emptyText ?? t('暂无数据', 'No records'))}
                </span>
              </div>
            )}
          </div>

          {cursorPager !== undefined
            ? cursorPager
            : data.length > defaultPageSize && (
                <div className="flex flex-wrap items-center justify-between gap-3 text-[0.8125rem] text-muted-foreground">
                  <div className="flex flex-wrap items-center gap-3">
                    <span>{t(`共 ${data.length} 条`, `${data.length} total`)}</span>
                    <div className="flex items-center gap-2">
                      <label htmlFor={pageSizeId}>{t('每页', 'Per page')}</label>
                      <Select
                        id={pageSizeId}
                        aria-label={t('每页条数', 'Rows per page')}
                        value={String(pagination.pageSize)}
                        className="w-20 tabular-nums pointer-fine:h-8"
                        contentClassName="min-w-20"
                        options={[10, 20, 50, 100].map((s) => ({
                          value: String(s),
                          label: String(s),
                        }))}
                        onValueChange={(val) =>
                          setPagination({ pageIndex: 0, pageSize: Number(val) })
                        }
                      />
                    </div>
                  </div>
                  <div className="flex items-center gap-1 tabular-nums">
                    <Button
                      variant="outline"
                      size="icon"
                      className="pointer-fine:size-8"
                      aria-label={t('首页', 'First page')}
                      disabled={!table.getCanPreviousPage()}
                      onClick={() => table.setPageIndex(0)}
                    >
                      <ChevronsLeft />
                    </Button>
                    <Button
                      variant="outline"
                      size="icon"
                      className="pointer-fine:size-8"
                      aria-label={t('上一页', 'Previous page')}
                      disabled={!table.getCanPreviousPage()}
                      onClick={() => table.previousPage()}
                    >
                      <ChevronLeft />
                    </Button>
                    {Array.from({ length: Math.min(totalPages, 5) }, (_, i) => startPage + i).map(
                      (index) => (
                        <Button
                          key={index}
                          size="icon"
                          variant={pagination.pageIndex === index ? 'default' : 'ghost'}
                          className="pointer-fine:size-8"
                          aria-current={pagination.pageIndex === index ? 'page' : undefined}
                          onClick={() => table.setPageIndex(index)}
                        >
                          {index + 1}
                        </Button>
                      )
                    )}
                    <Button
                      variant="outline"
                      size="icon"
                      className="pointer-fine:size-8"
                      aria-label={t('下一页', 'Next page')}
                      disabled={!table.getCanNextPage()}
                      onClick={() => table.nextPage()}
                    >
                      <ChevronRight />
                    </Button>
                    <Button
                      variant="outline"
                      size="icon"
                      className="pointer-fine:size-8"
                      aria-label={t('末页', 'Last page')}
                      disabled={!table.getCanNextPage()}
                      onClick={() => table.setPageIndex(totalPages - 1)}
                    >
                      <ChevronsRight />
                    </Button>
                  </div>
                </div>
              )}
        </>
      )}
    </section>
  )
}
