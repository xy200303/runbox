import WebSocket, { createWebSocketStream } from 'ws'
import { once } from 'node:events'
import type { ExecResult } from './types.js'

export interface TextRange {
  start_line?: number
  end_line?: number
  offset?: number
  max_lines?: number
  max_tokens?: number
}
export interface TextPage {
  start_byte?: number
  content: string
  start_line: number
  end_line: number
  total_lines: number
  next_byte?: number
}
export interface Edit {
  old_text: string
  new_text: string
  start_line?: number
}
export type TerminationReason = 'oom_killed' | 'timeout' | 'pids_limit' | 'canceled'

export interface Job {
  id: string
  status: 'running' | 'succeeded' | 'failed' | 'canceled' | 'timed_out'
  started_at: string
  finished_at?: string
  exit_code?: number
  output_bytes: number
  error?: string
  termination_reason?: TerminationReason
  oom_killed?: boolean
  timed_out?: boolean
  log_path?: string
  output_lines?: number
  log_truncated?: boolean
}
export interface JobOutput {
  output: string
  offset: number
  next_offset: number
  dropped_bytes: number
  status: Job['status']
  done: boolean
  log_path?: string
}
export type RunEvent =
  | { type: 'output' | 'stdout' | 'stderr'; data: string }
  | { type: 'exit'; result: ExecResult }
  | {
      type: 'error'
      error: {
        code: string; message: string
        log_path?: string; output_lines?: number; output_bytes?: number
        output_truncated?: boolean; log_truncated?: boolean
      }
    }
  | { type: 'ready' }

export interface TerminalOptions {
  log_on_overflow?: boolean
  max_output_lines?: number
  max_output_tokens?: number
  output_log?: string
  command?: string
  cols?: number
  rows?: number
  timeout_seconds?: number
}

export type TerminalInput =
  | { type: 'input'; data: string }
  | { type: 'resize'; cols: number; rows: number }
  | { type: 'interrupt' | 'close' }

export class Terminal {
  private readonly messages: AsyncIterator<unknown>

  private constructor(private readonly socket: WebSocket) {
    this.messages = createWebSocketStream(socket, { readableObjectMode: true })[Symbol.asyncIterator]()
  }

  static async open(url: string, headers: Headers, options: TerminalOptions): Promise<Terminal> {
    const auth: Record<string, string> = {}
    headers.forEach((v, k) => { auth[k] = v })
    const socket = new WebSocket(url.replace(/^http/, 'ws'), {
      headers: auth, handshakeTimeout: 10000, maxPayload: 1024 * 1024,
    })
    try {
      await once(socket, 'open')
      const session = new Terminal(socket)
      socket.send(JSON.stringify({ ...options, type: 'start' }))
      const event = await session.receive()
      if (event.type === 'error') throw new Error(event.error.message)
      if (event.type !== 'ready') throw new Error('Expected terminal ready message')
      return session
    } catch (error) {
      socket.terminate()
      throw error
    }
  }

  send(event: TerminalInput): void { this.socket.send(JSON.stringify(event)) }

  async receive(): Promise<RunEvent> {
    const message = await this.messages.next()
    if (message.done) throw new Error('Terminal closed')
    return JSON.parse(String(message.value)) as RunEvent
  }

  close(): void { this.socket.close() }
}

export function query(values: object): string {
  const params = new URLSearchParams()
  for (const [key, value] of Object.entries(values)) {
    if (value !== undefined) params.set(key, String(value))
  }
  return params.toString()
}
