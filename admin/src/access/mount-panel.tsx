import { useState } from 'react'
import { ArrowRight, FolderSymlink, Plus, LockKeyhole } from 'lucide-react'
import { toast } from 'sonner'
import { ApiError, request, useAdmin, refresh } from '../api'
import { Confirm, Pending, useUI } from '../ui'
import { Button } from '../components/ui/button'
import { Input } from '../components/ui/input'

type Rule = {
  source: string
  target: string
  mode: 'directory' | 'children'
  disabled?: boolean
}

export function MountPanel({ group, folder }: { group: string; folder: string }) {
  const { t } = useUI()
  const url = 'groups/' + encodeURIComponent(group) + '/mounts'
  const rules = useAdmin<{ mounts: Rule[] }>(url)
  const [draft, edit] = useState<Rule>()
  const [existing, setExisting] = useState(false)
  const [removing, remove] = useState<Rule>()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  function start(rule?: Rule) {
    setExisting(!!rule)
    setError('')
    edit(rule ?? { source: folder, target: folder, mode: 'directory' })
  }
  async function save(rule: Rule) {
    setBusy(true)
    setError('')
    try {
      await request(url, 'PUT', { ...rule, readonly: true })
      edit(undefined)
      await refresh(url)
      toast.success(
        t('挂载规则已保存，集群节点会自动同步。', 'Rule saved. Workers sync automatically.')
      )
    } catch (e) {
      const reason =
        e instanceof ApiError && e.status === 409
          ? t(
              '工作区路径与另一条规则重叠，请更换路径。',
              'This target overlaps another rule. Choose a different path.'
            )
          : t(
              '请确认共享目录已创建，两个路径均为相对路径。',
              'Check that the source exists and both paths are relative.'
            )
      setError(reason)
    } finally {
      setBusy(false)
    }
  }
  const items = rules.data?.mounts ?? []
  return (
    <section
      aria-label={t('工作区挂载', 'Workspace mounts')}
      className="grid gap-3 rounded-2xl border border-solid border-border/85 bg-card p-4 md:p-5"
    >
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="m-0 flex items-center gap-2 text-base font-semibold">
            <FolderSymlink className="size-4 text-primary" />
            {t('工作区挂载', 'Workspace mounts')}
          </h2>
          <p className="mt-1 mb-0 text-[0.8125rem] text-muted-foreground">
            {t(
              '先在下方创建文件夹，再把它挂到本组所有工作区。用户可读取和运行共享文件，不能修改原件。',
              'Create a folder below and mount it in every workspace in this group. Users can read and run the files, but cannot modify them.'
            )}
          </p>
        </div>
        {!draft && (
          <Button variant="outline" disabled={busy || !rules.data} onClick={() => start()}>
            <Plus />
            {folder ? t('挂载当前目录', 'Mount this folder') : t('添加挂载', 'Add mount')}
          </Button>
        )}
      </div>
      <Pending loading={rules.isLoading} error={rules.error} />
      {items.map((rule) => (
        <div
          key={rule.target}
          className="flex flex-wrap items-center gap-x-3 gap-y-1 border-0 border-t border-solid border-border/70 pt-3 text-sm"
        >
          <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2 break-all">
            <code>{rule.source}</code>
            <ArrowRight className="size-4 text-muted-foreground" />
            <code>./{rule.target}</code>
            <span className="inline-flex items-center gap-1 rounded-md bg-muted px-2 py-1 text-xs text-muted-foreground">
              <LockKeyhole className="size-3" />
              {rule.disabled
                ? t('已停用', 'Disabled')
                : rule.mode === 'children'
                  ? t('子目录只读', 'Read-only subfolders')
                  : t('整目录只读', 'Read-only folder')}
            </span>
          </div>
          <div className="flex flex-wrap gap-3">
            <Button
              variant="link"
              size="link"
              disabled={!!draft || busy}
              onClick={() => start(rule)}
            >
              {t('编辑', 'Edit')}
            </Button>
            <Button
              variant="link"
              size="link"
              disabled={!!draft || busy}
              onClick={() => void save({ ...rule, disabled: !rule.disabled })}
            >
              {rule.disabled ? t('启用', 'Enable') : t('停用', 'Disable')}
            </Button>
            <Button
              variant="link"
              size="link"
              className="text-destructive"
              disabled={!!draft || busy}
              onClick={() => remove(rule)}
            >
              {t('移除', 'Remove')}
            </Button>
          </div>
        </div>
      ))}
      {draft && (
        <form
          className="grid gap-3 rounded-xl bg-muted/50 p-4 text-sm"
          onSubmit={(e) => {
            e.preventDefault()
            if (!existing && items.some((m) => m.target === draft.target)) {
              setError(
                t('该目标已存在，请编辑已有规则。', 'Edit the existing rule for this target.')
              )
              return
            }
            void save(draft)
          }}
        >
          <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
            <label className="grid gap-1.5">
              {t('共享目录', 'Shared folder')}
              <Input
                required
                placeholder="builtin"
                value={draft.source}
                onChange={(e) => edit({ ...draft, source: e.target.value })}
              />
            </label>
            <label className="grid gap-1.5">
              {t('工作区内路径', 'Workspace path')}
              <Input
                required
                disabled={existing}
                placeholder="skills"
                value={draft.target}
                onChange={(e) => edit({ ...draft, target: e.target.value })}
              />
            </label>
          </div>
          <div className="flex flex-wrap gap-4">
            {(['directory', 'children'] as const).map((mode) => (
              <label key={mode} className="flex cursor-pointer items-center gap-1.5">
                <input
                  type="radio"
                  name="mount-mode"
                  className="accent-primary"
                  checked={mode === draft.mode}
                  onChange={() => edit({ ...draft, mode })}
                />
                {mode === 'directory'
                  ? t('整个目录只读', 'Whole folder')
                  : t('只挂载一级子目录', 'Immediate subfolders only')}
              </label>
            ))}
          </div>
          <p className="m-0 text-[0.8125rem] text-muted-foreground">
            {draft.mode === 'children'
              ? t(
                  '例如 builtin/report 会显示为 skills/report。用户仍能新建 skills/my-skill，源目录顶层文件不会共享。',
                  'For example, builtin/report appears at skills/report. Users can still create skills/my-skill. Top-level files stay private.'
                )
              : t(
                  '目标目录及其内容全部只读。同名私有文件会触发冲突，原文件会保留。',
                  'The entire target is read-only. Conflicting private files are preserved and reported.'
                )}
          </p>
          <div className="flex justify-end gap-2">
            <Button
              type="button"
              disabled={busy}
              variant="ghost"
              onClick={() => {
                edit(undefined)
                setError('')
              }}
            >
              {t('取消', 'Cancel')}
            </Button>
            <Button disabled={busy} type="submit">
              {t('保存挂载', 'Save mount')}
            </Button>
          </div>
        </form>
      )}
      {error && (
        <div role="alert" className="text-sm text-destructive">
          {error}
        </div>
      )}
      {removing && (
        <Confirm
          title={t('移除挂载', 'Remove mount')}
          body={t(
            '所有工作区将停止显示此目录，共享源文件会保留。',
            'This folder will disappear from all workspaces. The shared originals are kept.'
          )}
          close={() => remove(undefined)}
          action={async () => {
            await request(url + '?target=' + encodeURIComponent(removing.target), 'DELETE')
            await refresh(url)
          }}
        />
      )}
    </section>
  )
}
