import { Button } from './components/ui/button'
import { useState } from 'react'
import { useAdmin } from './api'
import type { Insights, Execution, Machine, TerminationReason } from './types'
import { bytes, date, short, terminationLabel, useGroupScope, useUI } from './ui'
import { AlertCircle, ArrowRight, CheckCircle2 } from 'lucide-react'

export const panel =
  'min-w-0 rounded-2xl border border-solid border-border/85 bg-card p-4 shadow-[0_1px_3px_rgb(15_23_42/0.03),0_1px_2px_rgb(15_23_42/0.02)] md:p-5'
export const hint = 'text-[0.8125rem] leading-5 text-muted-foreground'
export const title = 'm-0 text-[0.9375rem] font-semibold tracking-tight'

export function useInsights() {
  const { group, range, setRange } = useGroupScope()
  const params = new URLSearchParams({
    window: range,
    utc_offset: String(-new Date().getTimezoneOffset()),
  })
  if (group) params.set('group', group)
  const query = useAdmin<Insights>('insights?' + params, true, 10000)
  return { query, range, setRange }
}
function Segments({
  label,
  options,
  value,
  select,
}: {
  label: string
  options: [string, string][]
  value: string
  select: (id: string) => void
}) {
  return (
    <div className="inline-flex gap-0.5 rounded-xl bg-muted p-0.5" role="group" aria-label={label}>
      {options.map(([id, text]) => (
        <Button
          variant="ghost"
          size="sm"
          key={id}
          aria-pressed={id === value}
          className="whitespace-nowrap px-3 aria-pressed:bg-card aria-pressed:text-foreground aria-pressed:shadow-[0_1px_3px_rgb(15_23_42/0.12)]"
          onClick={() => select(id)}
        >
          {text}
        </Button>
      ))}
    </div>
  )
}

export function WindowPicker({
  range,
  setRange,
}: {
  range: string
  setRange: (v: string) => void
}) {
  const { t } = useUI()
  return (
    <Segments
      label={t('统计时段', 'Time range')}
      value={range}
      select={setRange}
      options={[
        ['today', t('今天', 'Today')],
        ['1h', t('近 1 小时', 'Last hour')],
        ['24h', t('近 24 小时', 'Last 24 hours')],
      ]}
    />
  )
}

export function duration(ms: number) {
  if (ms < 1000) return Math.round(ms) + ' ms'
  if (ms < 60000) return Number((ms / 1000).toFixed(2)) + ' s'
  if (ms < 3600000) return Number((ms / 60000).toFixed(1)) + ' min'
  return Number((ms / 3600000).toFixed(1)) + ' h'
}

export function Coverage({ data }: { data: Insights }) {
  const { t } = useUI()
  const start = Math.max(
    Date.parse(data.intervals[0]?.start ?? data.observed_at),
    Date.parse(data.coverage_start)
  )
  return (
    <div className={hint}>
      {data.partial && (
        <strong role="status" className="block text-warning">
          {t(
            '部分记录或节点数据缺失。执行统计只包含已收到的数据。',
            'Some records or nodes are missing. Totals cover received data only.'
          )}
        </strong>
      )}
      {t('记录覆盖 ', 'Recorded from ')}
      {date(new Date(start).toISOString())} – {date(data.observed_at)} ·{' '}
      {t(
        '按结束时间统计，每个节点最多保留最近 8,192 条，重启后重新采集。',
        'By finish time. Up to 8,192 records per node since restart.'
      )}
    </div>
  )
}

function Result({ e }: { e: Execution }) {
  const { t } = useUI()
  const reason = terminationLabel(e.reason as TerminationReason, t)
  return e.reason ? (
    <span className="flex items-center gap-1.5 text-destructive">
      <AlertCircle className="size-3.5" />
      {reason ??
        (e.exit_code != null
          ? t('退出码 ', 'Exit code ') + e.exit_code
          : t('执行出错', 'Execution error'))}
    </span>
  ) : (
    <span className="flex items-center gap-1.5 text-success">
      <CheckCircle2 className="size-3.5" />
      {t('成功', 'Succeeded')}
    </span>
  )
}

export function Executions({ data, compact = false }: { data: Insights; compact?: boolean }) {
  const { t } = useUI()
  const [failed, setFailed] = useState(location.hash === '#failures')
  const items = (failed ? data.failures : data.recent).slice(0, compact ? 6 : 50)
  return (
    <section className={panel}>
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h2 className={title}>{t('最近执行', 'Recent executions')}</h2>
        <div className="flex items-center gap-4 text-[0.8125rem]">
          <Segments
            label={t('执行结果', 'Execution result')}
            value={failed ? 'failed' : 'all'}
            select={(v) => setFailed(v === 'failed')}
            options={[
              ['all', t('全部', 'All')],
              ['failed', t('只看未成功', 'Unsuccessful')],
            ]}
          />
          {compact && (
            <Button
              variant="link"
              size="link"
              render={<a href={failed ? '#failures' : '#history'} />}
              className="gap-1 text-xs"
            >
              {t('任务管理', 'Tasks')}
              <ArrowRight className="size-3.5" />
            </Button>
          )}
        </div>
      </div>
      {!items.length ? (
        <p className={hint + ' mt-5'}>
          {failed
            ? t(
                '已收到的记录中没有失败、超时或取消的执行。',
                'No failed, canceled or timed-out executions in the available records.'
              )
            : t(
                '这个时段还没有执行结束。命令、会话、后台任务和终端结束后会出现在这里。',
                'Completed commands, session code, jobs and terminal sessions will appear here.'
              )}
        </p>
      ) : (
        <div className="mt-3 overflow-auto">
          <table className="w-full border-collapse text-left text-[0.8125rem] whitespace-nowrap">
            <thead className="text-xs text-muted-foreground">
              <tr>
                {[
                  t('结束时间', 'Finished'),
                  t('类型', 'Type'),
                  t('分组', 'Group'),
                  t('命名空间', 'Namespace'),
                  t('工作区', 'Workspace'),
                  t('结果', 'Result'),
                  t('耗时', 'Duration'),
                ].map((label) => (
                  <th key={label} className="py-2 pr-5 font-normal last:text-right">
                    {label}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {items.map((e, i) => (
                <tr
                  key={i}
                  className="border-0 border-t border-solid border-border/70 [&>td]:py-2.5 [&>td]:pr-5"
                >
                  <td className="tabular-nums">{date(e.finished_at)}</td>
                  <td>
                    {e.kind === 'job'
                      ? t('后台任务', 'Job')
                      : e.kind === 'terminal'
                        ? t('终端', 'Terminal')
                        : e.kind === 'session'
                          ? t('会话代码', 'Session code')
                          : t('命令', 'Command')}
                  </td>
                  <td>{e.group}</td>
                  <td>{e.namespace || t('默认', 'Default')}</td>
                  <td>
                    {e.stateless ? (
                      t('临时工作区', 'Temporary')
                    ) : (
                      <code title={e.identity_hash}>{short(e.identity_hash)}</code>
                    )}
                    {e.node_id && (
                      <small title={e.node_id} className="ml-2 text-muted-foreground">
                        {t('节点 ', 'Node ')}
                        {short(e.node_id)}
                      </small>
                    )}
                  </td>
                  <td>
                    <Result e={e} />
                  </td>
                  <td className="text-right tabular-nums">{duration(e.duration_ms)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  )
}

export function MachineUsage({ machine: m }: { machine: Machine }) {
  const { t } = useUI()
  const v = m.volume
  const usage = (label: string, value?: number, total?: number, percent = false) => {
    const n = value != null && total ? Math.max(0, Math.min(100, (value * 100) / total)) : undefined
    return (
      <div>
        <div className="mb-2 flex flex-wrap items-baseline justify-between gap-1 text-[0.8125rem]">
          <span>{label}</span>
          {n == null ? (
            <span className={hint}>{t('暂未采集', 'No sample yet')}</span>
          ) : (
            <span className="tabular-nums">
              <span className="text-xs text-muted-foreground">
                {!percent && bytes(value) + ' / ' + bytes(total) + '  '}
              </span>
              <b className="ml-2 font-medium">{n.toFixed(1)}%</b>
            </span>
          )}
        </div>
        {n != null && (
          <div
            role="meter"
            aria-label={label}
            aria-valuenow={Math.round(n)}
            aria-valuemin={0}
            aria-valuemax={100}
            className="h-1.5 overflow-hidden rounded-full bg-muted"
          >
            <div
              className={'h-full rounded-full ' + (n >= 90 ? 'bg-warning' : 'bg-primary')}
              style={{ width: n + '%' }}
            />
          </div>
        )}
      </div>
    )
  }
  return (
    <div className="grid min-w-0 gap-4">
      {usage(t('CPU 使用率', 'CPU used'), m.cpu_percent, 100, true)}
      {usage(t('已用内存', 'Memory used'), m.memory_used, m.memory_total)}
      {usage(
        t('工作区所在磁盘', 'Workspace disk'),
        v.available ? v.bytes_total - v.bytes_free : undefined,
        v.bytes_total
      )}
      {v.allocation_blocked && (
        <strong className="text-xs text-destructive">
          {t(
            '剩余空间或文件索引不足，已暂停分配工作区。',
            'Workspace allocation paused. Check free space and file indexes.'
          )}
        </strong>
      )}
    </div>
  )
}
