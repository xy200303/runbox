import { createReadStream } from 'node:fs'
import { randomUUID } from 'node:crypto'
import { Readable } from 'node:stream'
import type { ByteStream, FileUpload } from './types.js'

export function multipartBody(
  fields: Record<string, string>,
  files: FileUpload[],
  fileField: string,
): { body: ReadableStream<Uint8Array>; contentType: string } {
  const boundary = `----runbox${randomUUID().replace(/-/g, '')}`
  const encoder = new TextEncoder()

  async function* frames(): AsyncGenerator<Uint8Array> {
    const manifest = JSON.stringify(files.map(({ path }) => ({ path })))
    for (const [name, value] of Object.entries({ ...fields, manifest })) {
      yield encoder.encode(
        `--${boundary}\r\nContent-Disposition: form-data; name="${escapeName(name)}"\r\n\r\n${value}\r\n`,
      )
    }
    for (const file of files) {
      const contentType = file.contentType ?? 'application/octet-stream'
      if (/[\r\n]/.test(contentType)) throw new Error('invalid content type')
      yield encoder.encode(
        `--${boundary}\r\nContent-Disposition: form-data; name="${fileField}"; filename="blob"\r\nContent-Type: ${contentType}\r\n\r\n`,
      )
      for await (const chunk of chunksOf(file)) yield chunk
      yield encoder.encode('\r\n')
    }
    yield encoder.encode(`--${boundary}--\r\n`)
  }

  const body = Readable.toWeb(Readable.from(frames())) as ReadableStream<Uint8Array>
  return { body, contentType: `multipart/form-data; boundary=${boundary}` }
}

export async function* chunksOf(file: FileUpload): AsyncGenerator<Uint8Array> {
  const given = [file.data !== undefined, file.localPath !== undefined, file.stream !== undefined]
  if (given.filter(Boolean).length !== 1) {
    throw new Error('file must have exactly one of data, localPath or stream')
  }
  if (file.data !== undefined) {
    if (file.data instanceof Blob) {
      yield new Uint8Array(await file.data.arrayBuffer())
      return
    }
    if (typeof file.data === 'string') {
      yield new TextEncoder().encode(file.data)
      return
    }
    yield file.data
    return
  }
  if (file.localPath !== undefined) {
    for await (const chunk of createReadStream(file.localPath)) yield toBytes(chunk)
    return
  }
  const stream = file.stream as ByteStream
  if (isWebStream(stream)) {
    const reader = stream.getReader()
    for (;;) {
      const { done, value } = await reader.read()
      if (done) return
      if (value) yield toBytes(value)
    }
  }
  for await (const chunk of stream as AsyncIterable<unknown>) yield toBytes(chunk)
}

function isWebStream(stream: unknown): stream is ReadableStream<Uint8Array> {
  return typeof (stream as ReadableStream).getReader === 'function'
}

function toBytes(chunk: unknown): Uint8Array {
  if (chunk instanceof Uint8Array) return chunk
  if (typeof chunk === 'string') return new TextEncoder().encode(chunk)
  throw new Error(`unsupported stream chunk: ${typeof chunk}`)
}

function escapeName(value: string): string {
  return value.replace(/\\/g, '_').replace(/"/g, '_').replace(/[\r\n]/g, '_')
}

export function filenameFromDisposition(header: string | null): string | null {
  if (!header) return null
  const encoded = /filename\*=UTF-8''([^;]+)/i.exec(header)
  if (encoded) {
    try {
      return decodeURIComponent(encoded[1].trim())
    } catch {
      return encoded[1].trim()
    }
  }
  const plain = /filename="?([^";]+)"?/i.exec(header)
  return plain ? plain[1].trim() : null
}
