import type { Group, GroupNetworkMode, Token, TokenRoleName } from '../types'
export type Issued = Token & { token: string }
export interface GroupFormValues {
  name: string
  description: string
  workspace_dir: string
  isolation: 'shared' | 'dedicated' | 'ephemeral'
  image: string
  network_mode: GroupNetworkMode
  cpus: string
  memory_mb: string
  pids: string
  runtime: '' | 'runc' | 'runsc'
  idle_ttl_seconds: string
  retention_seconds: string
  issueToken: boolean
  tokenRole: TokenRoleName
}

export function groupForm(initial: Group | undefined, canIssueToken: boolean): GroupFormValues {
  return {
    name: initial?.name || '',
    description: initial?.description || '',
    workspace_dir: initial?.workspace_dir || '',
    isolation: initial?.isolation || 'shared',
    image: initial?.image || '',
    network_mode: initial?.network_mode || (initial?.network_none ? 'none' : 'public_only'),
    cpus: initial?.cpus ? String(initial.cpus) : '',
    memory_mb: initial?.memory_mb ? String(initial.memory_mb) : '',
    pids: initial?.pids ? String(initial.pids) : '',
    runtime: initial?.runtime || '',
    idle_ttl_seconds: initial?.idle_ttl_seconds ? String(initial.idle_ttl_seconds) : '',
    retention_seconds: initial?.retention_seconds ? String(initial.retention_seconds) : '',
    issueToken: !initial && canIssueToken,
    tokenRole: 'group_admin',
  }
}
export function grantGroups(
  initial: Token | undefined,
  defaultGroup: string | undefined,
  groupNames: string[]
): string[] {
  if (initial?.groups?.length && !initial.groups.includes('*')) {
    return [...initial.groups]
  }
  if (initial?.name && initial.name !== 'default') {
    return [initial.name]
  }
  if (defaultGroup && groupNames.includes(defaultGroup)) {
    return [defaultGroup]
  }
  return [groupNames[0] || 'default']
}
export function grantPayload(label: string, role: TokenRoleName, groups: string[]) {
  return {
    label: label.trim(),
    role,
    groups: role === 'superadmin' ? ['*'] : groups.filter((name) => name !== '*'),
  }
}
