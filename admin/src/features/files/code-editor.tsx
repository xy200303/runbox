import { useEffect, useRef } from 'react'
import { editor, languages } from 'monaco-editor/editor'
import EditorWorker from 'monaco-editor/editor/editor.worker.js?worker'
import JsonWorker from 'monaco-editor/languages/features/json/json.worker.js?worker'
import { jsonDefaults } from 'monaco-editor/languages/features/json/register'
import 'monaco-editor/features/codeEditor/register'
import 'monaco-editor/features/codicon/register'
import 'monaco-editor/features/tokenization/register'
import 'monaco-editor/features/bracketMatching/register'
import 'monaco-editor/features/clipboard/register'
import 'monaco-editor/features/comment/register'
import 'monaco-editor/features/contextmenu/register'
import 'monaco-editor/features/find/register'
import 'monaco-editor/features/folding/register'
import 'monaco-editor/features/gotoLine/register'
import 'monaco-editor/features/indentation/register'
import 'monaco-editor/features/linesOperations/register'
import 'monaco-editor/features/multicursor/register'
import 'monaco-editor/features/unicodeHighlighter/register'
import 'monaco-editor/features/wordOperations/register'
import 'monaco-editor/features/wordHighlighter/register'
import 'monaco-editor/features/toggleTabFocusMode/register'
import 'monaco-editor/languages/definitions/go/register'
import 'monaco-editor/languages/definitions/python/register'
import 'monaco-editor/languages/definitions/shell/register'
import 'monaco-editor/languages/definitions/javascript/register'
import 'monaco-editor/languages/definitions/typescript/register'
import 'monaco-editor/languages/definitions/sql/register'
import 'monaco-editor/languages/definitions/yaml/register'
import 'monaco-editor/languages/definitions/html/register'
import 'monaco-editor/languages/definitions/css/register'
import 'monaco-editor/languages/definitions/markdown/register'
import 'monaco-editor/languages/definitions/java/register'
import 'monaco-editor/languages/definitions/cpp/register'
import 'monaco-editor/languages/definitions/rust/register'
import 'monaco-editor/languages/definitions/xml/register'
import 'monaco-editor/languages/definitions/ini/register'
import 'monaco-editor/languages/definitions/dockerfile/register'
import 'monaco-editor/languages/definitions/powershell/register'
import 'monaco-editor/languages/definitions/ruby/register'
import 'monaco-editor/languages/definitions/php/register'
import 'monaco-editor/languages/definitions/lua/register'

self.MonacoEnvironment = {
  getWorker: (_, label) => (label === 'json' ? new JsonWorker() : new EditorWorker()),
}
// Never resolve schema URLs supplied by a workspace.
jsonDefaults.setDiagnosticsOptions({ validate: true, enableSchemaRequest: false })

function language(file: string) {
  const name = file.toLowerCase()
  return (
    languages
      .getLanguages()
      .find(
        (lang) =>
          lang.extensions?.some((s) => name.endsWith(s.toLowerCase())) ||
          lang.filenames?.some((s) => name === s.toLowerCase())
      )?.id ?? 'plaintext'
  )
}

interface Props {
  name: string
  value: string
  readOnly: boolean
  dark: boolean
  change: (v: string) => void
}

export default function CodeEditor({ name, value, readOnly, dark, change }: Props) {
  const host = useRef<HTMLDivElement>(null)
  const instance = useRef<editor.IStandaloneCodeEditor | null>(null)
  useEffect(() => {
    const view = editor.create(host.current!, {
      value,
      language: language(name),
      ariaLabel: name,
      readOnly,
      theme: document.documentElement.classList.contains('dark') ? 'vs-dark' : 'vs',
      automaticLayout: true,
      fontSize: 14,
      lineHeight: 22,
      tabSize: 4,
      minimap: { enabled: false },
      lineNumbersMinChars: 3,
      scrollBeyondLastLine: false,
      contextmenu: true,
      links: false,
      wordWrap: 'on',
      padding: { top: 12, bottom: 12 },
      renderLineHighlight: 'gutter',
      stickyScroll: { enabled: false },
      unusualLineTerminators: 'off',
    })
    instance.current = view
    const sub = view.onDidChangeModelContent(() =>
      change(view.getModel()!.getValue(undefined, true))
    )
    return () => {
      sub.dispose()
      view.dispose()
      instance.current = null
    }
  }, [name, value, change])
  useEffect(() => editor.setTheme(dark ? 'vs-dark' : 'vs'), [dark])
  useEffect(() => instance.current?.updateOptions({ readOnly }), [readOnly])
  return <div ref={host} className="min-h-0 w-full min-w-0 flex-1 overflow-hidden" />
}
