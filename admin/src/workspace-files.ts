import { useAdmin, request, ApiError } from './api'
import type { Identity } from './types'

export type FileLocation = (Identity & { shared?: false }) | { shared: true; group: string }
export interface Entry {
  readonly?: boolean
  mounted?: boolean
  name: string
  path: string
  is_dir: boolean
  is_link?: boolean
  size: number
  modified: string
}

export type Operation = {
  action: 'mkdir' | 'create' | 'rename' | 'move' | 'copy' | 'delete' | 'extract'
  paths: string[]
  destination?: string
}

export type Outcome = { path: string; error?: string }
export type Offsets = Map<string, number>
export const parentPath = (path: string) => path.split('/').slice(0, -1).join('/')
export const childPath = (path: string, name: string) => (path ? path + '/' + name : name)

export function fileURL(
  w: FileLocation,
  resource: 'files' | 'transfers' | 'text',
  params: Record<string, string> = {}
) {
  if (w.shared) {
    const suffix = resource === 'files' ? '' : resource === 'text' ? '/text' : '/file'
    return (
      'groups/' +
      encodeURIComponent(w.group) +
      '/shared' +
      suffix +
      '?' +
      new URLSearchParams(params)
    )
  }
  return (
    'identities/' +
    w.identity_hash +
    '/' +
    resource +
    '?' +
    new URLSearchParams({
      group: w.group || 'default',
      namespace: w.namespace,
      ...params,
    })
  )
}

export function useFolder(w: FileLocation, path: string, offset: number) {
  return useAdmin<{ entries: Entry[]; next?: number; readonly?: boolean }>(
    fileURL(w, 'files', { path, offset: String(offset) })
  )
}

export function sortedEntries(rows: Entry[] = []) {
  return [...rows].sort(
    (a, b) =>
      Number(b.is_dir) - Number(a.is_dir) ||
      a.name.localeCompare(b.name, undefined, { numeric: true })
  )
}

export async function operate(w: FileLocation, op: Operation) {
  return (await request<{ results: Outcome[] }>(fileURL(w, 'files'), 'POST', op)).results
}

async function presign(w: FileLocation, method: 'GET' | 'PUT', path: string) {
  if (w.shared) return '/admin/v1/' + fileURL(w, 'transfers', { path })
  const { url } = await request<{ url: string }>(fileURL(w, 'transfers'), 'POST', { method, path })
  if (url.startsWith('/admin/v1/path?')) return url
  const worker = new URL(url)
  if (
    worker.protocol !== 'https:' ||
    worker.pathname !== '/v1/path' ||
    worker.username ||
    worker.password ||
    !worker.search ||
    worker.hash
  )
    throw new Error('Invalid workspace transfer URL')
  return worker.href
}

export async function download(w: FileLocation, row: Entry) {
  const link = document.createElement('a')
  link.href = await presign(w, 'GET', row.path)
  link.download = row.name
  link.rel = 'noreferrer noopener'
  link.target = '_blank'
  link.click()
}

export async function upload(w: FileLocation, path: string, file: File): Promise<Outcome> {
  const rel = childPath(path, file.name)
  if (w.shared) {
    try {
      await request(fileURL(w, 'transfers', { path: rel, create_only: 'true' }), 'PUT', file)
      return { path: rel }
    } catch (e) {
      return { path: rel, error: e instanceof ApiError && e.status === 409 ? 'exists' : 'failed' }
    }
  }
  const url = await presign(w, 'PUT', rel)
  const response = await fetch(url, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/octet-stream' },
    credentials: 'omit',
    redirect: 'error',
    referrerPolicy: 'strict-origin',
    body: file,
  })
  if (response.ok) return { path: rel }
  const info = await response.json().catch(() => null)
  if (info?.code === 'busy' || info?.code === 'exists') return { path: rel, error: info.code }
  const errors: Record<number, string> = {
    400: 'bad_request',
    403: 'forbidden',
    404: 'not_found',
    413: 'too_large',
    429: 'busy',
  }
  return { path: rel, error: errors[response.status] || 'failed' }
}
