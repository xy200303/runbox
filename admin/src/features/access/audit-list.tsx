import { useMemo } from 'react'
import type { ColumnDef } from '@tanstack/react-table'
import type { Audit } from '@/types'
import { useAdmin, refresh } from '@/api'
import { DataTable, RecordDetails, RecordId } from '@/components/data-table'
import { useUI, date } from '@/ui'
import type { ReactNode } from 'react'

function actionText(action: string, t: (zh: string, en: string) => string) {
  const labels: Record<string, string> = {
    'token.create': t('创建令牌', 'Created token'),
    'token.issue': t('签发令牌', 'Issued token'),
    'token.rotate': t('轮换令牌', 'Rotated token'),
    'token.revoke': t('撤销令牌', 'Revoked token'),
    'token.update': t('修改令牌', 'Updated token'),
    'group.create': t('创建分组', 'Created group'),
    'group.update': t('修改分组', 'Updated group'),
    'group.delete': t('删除分组', 'Deleted group'),
    'workspace.create': t('请求新建文件', 'Requested file creation'),
    'workspace.upload': t('请求上传文件', 'Requested file upload'),
    'workspace.mkdir': t('请求新建文件夹', 'Requested folder creation'),
    'workspace.move': t('请求移动文件', 'Requested move'),
    'workspace.copy': t('请求复制文件', 'Requested copy'),
    'workspace.rename': t('请求重命名', 'Requested rename'),
    'workspace.delete': t('请求删除文件或目录', 'Requested file or folder deletion'),
    'workspace.download': t('请求下载文件', 'Requested file download'),
    'workspace.read': t('请求查看文件', 'Requested file contents'),
    'workspace.write': t('请求保存文件', 'Requested file replacement'),
    'workspace.browse': t('请求浏览目录', 'Requested directory listing'),
    'task.stop.request': t('请求停止任务', 'Requested job stop'),
    'settings.update': t('修改资源配置', 'Changed resource settings'),
    'policy.update': t('修改资源策略', 'Updated policy'),
    'cluster.initialize': t('初始化集群', 'Initialized cluster'),
    'node.join': t('节点申请加入', 'Node requested access'),
    'node.approve': t('批准节点', 'Approved node'),
    'node.drain': t('暂停调度', 'Paused placement'),
    'node.resume': t('恢复调度', 'Resumed placement'),
    'node.remove': t('移除节点', 'Removed node'),
    'join.rotate': t('轮换加入令牌', 'Rotated join token'),
    'join.reveal': t('查看加入令牌', 'Viewed join token'),
    'join.configure': t('修改加入设置', 'Updated join settings'),
  }
  return labels[action] ?? action
}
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
        (x) =>
          !keyword ||
          actionText(x.action, t).toLowerCase().includes(keyword) ||
          JSON.stringify(Object.values(x)).toLowerCase().includes(keyword)
      ),
    [events.data?.events, keyword, t]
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
        cell: ({ row }) => (
          <div>
            {actionText(row.original.action, t)}
            {actionText(row.original.action, t) !== row.original.action && (
              <code className="block text-xs text-muted-foreground">{row.original.action}</code>
            )}
          </div>
        ),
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
      title={t('审计日志', 'Audit Log')}
      description={t(
        '记录配置修改、令牌操作与工作区文件访问。时间按当前浏览器时区显示。',
        'Records configuration changes, token operations and workspace file access in local time.'
      )}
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
