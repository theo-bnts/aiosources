import { Suspense, lazy, type ComponentProps } from 'react'
import { Loading } from '@/components/common'
import type { CodeEditor as CodeEditorComponent } from '@/components/code-editor'

let codeEditorPromise: Promise<{ default: typeof CodeEditorComponent }> | null = null

function loadCodeEditor() {
  if (!codeEditorPromise) {
    codeEditorPromise = import('@/components/code-editor').then((mod) => ({
      default: mod.CodeEditor,
    }))
  }
  return codeEditorPromise
}

export function preloadCodeEditor() {
  void loadCodeEditor().catch(() => {
    codeEditorPromise = null
  })
}

const LazyCodeEditorImpl = lazy(loadCodeEditor)

export function CodeEditor(props: ComponentProps<typeof CodeEditorComponent>) {
  return (
    <Suspense fallback={<Loading label="Loading editor" />}>
      <LazyCodeEditorImpl {...props} />
    </Suspense>
  )
}
