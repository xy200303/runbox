import { useQuery, QueryClient } from '@tanstack/react-query'
import type { Session } from './types'

export const cache = new QueryClient({
  defaultOptions: { queries: { retry: false, staleTime: 1500, gcTime: 60000 } },
})
export class ApiError extends Error {
  status: number
  constructor(status: number, message: string) {
    super(message)
    this.status = status
  }
}
export async function request<T>(
  path: string,
  method = 'GET',
  payload?: unknown,
  login?: string,
  signal?: AbortSignal
): Promise<T> {
  const headers = new Headers({ Accept: 'application/json' })
  const session = cache.getQueryData<Session>(['session'])
  if (login) headers.set('Authorization', 'Bearer ' + login)
  else if (method !== 'GET' && session) headers.set('X-CSRF-Token', session.csrf_token)
  if (payload !== undefined)
    headers.set(
      'Content-Type',
      payload instanceof Blob ? 'application/octet-stream' : 'application/json'
    )
  const response = await fetch('/admin/v1/' + path, {
    method,
    headers,
    body: payload instanceof Blob ? payload : JSON.stringify(payload),
    signal,
    redirect: 'error',
    cache: 'no-store',
    credentials: 'same-origin',
  })
  if (!response.ok) {
    if (
      response.status === 401 &&
      !login &&
      session &&
      cache.getQueryData(['session']) === session
    ) {
      window.dispatchEvent(new Event('runbox-expired'))
    }
    const info = await response.json().catch(() => null)
    throw new ApiError(response.status, info?.message || response.statusText)
  }
  return response.status === 204 ? (undefined as T) : response.json()
}
export function useAdmin<T>(path: string, enabled = true, interval: number | false = false) {
  return useQuery({
    queryKey: [path],
    enabled,
    refetchInterval: interval,
    queryFn: ({ signal }) => request<T>(path, 'GET', undefined, undefined, signal),
  })
}

export function refresh(...paths: string[]) {
  return cache.invalidateQueries({
    predicate: (q) => paths.some((p) => String(q.queryKey[0]).split('?')[0] === p),
  })
}
