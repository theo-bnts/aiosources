import { useMemo, type ReactNode } from 'react'
import CodeMirror from '@uiw/react-codemirror'
import { json } from '@codemirror/lang-json'
import { xml } from '@codemirror/lang-xml'
import { EditorView } from '@codemirror/view'
import { InfoTip } from '@/components/ui/info-tip'

const editorTheme = EditorView.theme(
  {
    '&': { backgroundColor: '#161616', color: '#dedede' },
    '.cm-gutters': { backgroundColor: '#1c1c1c', color: '#8c8c8c' },
    '.cm-activeLine, .cm-activeLineGutter': { backgroundColor: 'rgb(var(--accent-glow) / 0.1)' },
    '.cm-selectionBackground, &.cm-focused .cm-selectionBackground': {
      backgroundColor: 'var(--selection-bg)',
    },
    '.cm-cursor': { borderLeftColor: 'var(--primary)' },
  },
  { dark: true },
)

export function CodeEditor({
  value,
  onChange,
  language = 'json',
  label,
  height = '460px',
  readOnly = false,
  placeholder,
  help,
  ariaInvalid,
  ariaDescribedBy,
}: {
  value: string
  onChange?: (value: string) => void
  language?: 'json' | 'xml' | 'text'
  label: string
  height?: string
  readOnly?: boolean
  placeholder?: string
  help?: ReactNode
  ariaInvalid?: boolean
  ariaDescribedBy?: string
}) {
  const extensions = useMemo(
    () => [
      editorTheme,
      EditorView.lineWrapping,
      EditorView.contentAttributes.of({
        'aria-label': label,
        ...(ariaInvalid ? { 'aria-invalid': 'true' } : {}),
        ...(ariaDescribedBy ? { 'aria-describedby': ariaDescribedBy } : {}),
      }),
      ...(language === 'json' ? [json()] : language === 'xml' ? [xml()] : []),
    ],
    [language, label, ariaInvalid, ariaDescribedBy],
  )
  return (
    <div className="min-w-0 space-y-2">
      {help && (
        <div className="flex min-w-0 items-center gap-1.5 text-sm font-medium">
          <span>{label}</span>
          <InfoTip label={label}>{help}</InfoTip>
        </div>
      )}
      <div className="editor-frame">
        <CodeMirror
          value={value}
          onChange={onChange}
          height={height}
          theme="dark"
          placeholder={placeholder}
          extensions={extensions}
          readOnly={readOnly}
          editable={!readOnly}
          basicSetup={{
            foldGutter: true,
            highlightActiveLine: !readOnly,
            highlightActiveLineGutter: !readOnly,
          }}
          indentWithTab={false}
        />
      </div>
    </div>
  )
}
