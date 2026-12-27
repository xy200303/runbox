import { useMemo } from 'react'
import type { ColumnDef } from '@tanstack/react-table'
import type { Audit } from '../types'
import { useAdmin, refresh } from '../api'
import { DataTable, RecordDetails, RecordId } from '../components/data-table'
import { useUI, date } from '../ui'
import type { ReactNode } from 'react'

export function AuditList({
  keyword,
  filterBar,
  selectedGroup,
}: {
  keyword: string
  filterBar: ReactNode
  selectedGroup?: string
}) {
  const { t } = useUI()
  const auditPath = selectedGroup ? 'audit?group=' + encodeURIComponent(selectedGroup) : 'audit'
  const events = useAdmin<{ events: Audit[] }>(auditPath, true, 15000)
  const auditRows = useMemo(
    () =>
      (events.data?.events ?? []).filter(
        (x) => !keyword || JSON.stringify(Object.values(x)).toLowerCase().includes(keyword)
      ),
    [events.data?.events, keyword]
  )

  const auditColumns = useMemo<ColumnDef<Audit>[]>(
    () => [
      {
        header: t('时间', 'Time'),
        accessorKey: 'created_at',
        size: 155,
        cell: ({ row }) => date(row.original.created_at),
      },
      {
        header: t('事件', 'Action'),
        accessorKey: 'action',
        size: 185,
        cell: ({ row }) => <code className="whitespace-nowrap">{row.original.action}</code>,
      },
      {
        header: t('分组', 'Group'),
        accessorKey: 'group',
        size: 120,
        cell: ({ row }) => (row.original.group ? <code>{row.original.group}</code> : '—'),
      },
      {
        header: t('操作者', 'Actor'),
        accessorKey: 'actor',
        size: 170,
        cell: ({ row }) => <RecordId label={t('操作者', 'Actor')} value={row.original.actor} />,
      },
      {
        header: t('目标', 'Target'),
        accessorKey: 'target',
        size: 180,
        cell: ({ row }) => <RecordId label={t('目标', 'Target')} value={row.original.target} />,
      },
      {
        header: t('变更内容', 'Changes'),
        accessorKey: 'changes',
        size: 220,
        cell: ({ row }) => (
          <span className="block max-w-64 truncate" title={row.original.changes || ''}>
            {row.original.changes || row.original.replacement || '—'}
          </span>
        ),
      },
      {
        header: t('操作', 'Actions'),
        id: 'actions',
        size: 112,
        enableHiding: false,
        cell: ({ row: { original: item } }) => (
          <RecordDetails
            title={t('审计详情', 'Audit details')}
            fields={[
              [t('时间', 'Time'), date(item.created_at)],
              [t('事件', 'Action'), <code key="act">{item.action}</code>],
              [t('分组', 'Group'), item.group || '—'],
              [
                t('操作者', 'Actor'),
                <RecordId key="actor" full label={t('操作者', 'Actor')} value={item.actor} />,
              ],
              [
                t('目标', 'Target'),
                <RecordId key="target" full label={t('目标', 'Target')} value={item.target} />,
              ],
              [
                t('请求编号', 'Request ID'),
                item.request_id ? (
                  <RecordId key="req" full label="Request ID" value={item.request_id} />
                ) : (
                  '—'
                ),
              ],
              [t('变更内容', 'Changes'), item.changes || item.replacement || '—'],
            ]}
          />
        ),
      },
    ],
    [t]
  )

  return (
    <DataTable<Audit>
      title={t('审计记录', 'Audit Log')}
      rowKey="id"
      data={auditRows}
      columns={auditColumns}
      selectable
      loading={events.isPending}
      error={events.error instanceof Error ? events.error.message : null}
      onRefresh={() => void refresh('audit')}
      exportFileName="runbox_audit"
      filters={filterBar}
      emptyText={t('暂无审计记录', 'No audit events')}
    />
  )
}
