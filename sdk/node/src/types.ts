import type { Readable } from 'node:stream'
import type { IsolationTier } from './routes.js'
import type { TerminationReason } from './operations.js'

export const Isolation = {
  Shared: 'shared',
  Dedicated: 'dedicated',
  Ephemeral: 'ephemeral',
} as const

export const PolicyIsolation = {
  Shared: 0,
  Dedicated: 1,
  Ephemeral: 2,
} as const

export const PolicyRuntime = {
  Runc: 0,
  Runsc: 1,
} as const

export const GroupNetworkMode = {
  PublicOnly: 'public_only',
  None: 'none',
  Full: 'full',
} as const

export type GroupEgressMode = (typeof GroupNetworkMode)[keyof typeof GroupNetworkMode]

export const TokenRole = {
  Superadmin: 'superadmin',
  GroupAdmin: 'group_admin',
  GroupRunner: 'group_runner',
  GroupViewer: 'group_viewer',
} as const

export type BuiltinTokenRole = (typeof TokenRole)[keyof typeof TokenRole]

export interface Identity {
  identity: string
  namespace?: string
  group?: string
}

export interface ClientOptions {
  /** Omit to discover Worker routing, true to force it, false to use the Server only. */
  cluster?: boolean
  allowHttpCluster?: boolean
  baseUrl: string
  token?: string
  group?: string
  identity?: string
  namespace?: string
  isolation?: IsolationTier
  stateless?: boolean
  fetch?: typeof fetch
}

/** Any readable source the client can forward without buffering it first. */
export type ByteStream =
  | NodeJS.ReadableStream
  | ReadableStream<Uint8Array>
  | AsyncIterable<Uint8Array>

export interface FileUpload {
  path: string
  data?: Blob | Uint8Array | string
  localPath?: string
  /** An incoming request body, a stream from another service, or any async iterable. */
  stream?: ByteStream
  contentType?: string
}

/** A streamed download plus the headers needed to forward it unchanged. */
export interface PathStream {
  stream: Readable
  /** Content-Length from the runner, or null when it streams without one. */
  size: number | null
  contentType: string | null
  /** Filename parsed from Content-Disposition, or null. */
  name: string | null
}

export interface SessionOptions {
  idleTimeoutSeconds?: number
  lifetimeSeconds?: number
  identity?: Identity
}

export interface Session {
  id: string
  runtime: 'shell' | 'python' | 'node'
  status: 'idle' | 'running' | 'closed'
  started_at: string
  last_active_at: string
  expires_at: string
  idle_timeout_seconds: number
}
export interface ExecOptions {
  skipOutputs?: boolean
  timeoutSeconds?: number
  files?: FileUpload[]
  secrets?: Record<string, string>
  maxOutputLines?: number
  maxOutputTokens?: number
  outputLog?: string
  identity?: Identity
}

export interface UploadOptions {
  identity?: Identity
}

export interface UploadedFile {
  path: string
  name: string
  size: number
}

export interface ExecResult {
  exit_code: number
  stdout: string
  files: UploadedFile[]
  duration_ms?: number
  queue_ms?: number
  termination_reason?: TerminationReason
  oom_killed?: boolean
  timed_out?: boolean
  log_path?: string
  output_lines?: number
  output_bytes?: number
  output_truncated?: boolean
  output_preview?: string
  log_truncated?: boolean
}

export interface ListEntry {
  readonly?: boolean
  mounted?: boolean
  is_link?: boolean
  name: string
  path: string
  size: number
  is_dir: boolean
  modified: string
}

export interface TransferRequest {
  method: 'GET' | 'PUT'
  path: string
  max_bytes: number
  origin?: string
  ttl_seconds?: number
}

export interface Transfer extends Pick<TransferRequest, 'method' | 'path' | 'max_bytes'> {
  token: string
  expires_at: string
}
