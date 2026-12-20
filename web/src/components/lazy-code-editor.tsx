import { Suspense, lazy, type ComponentProps } from 'react'
import { Loading } from '@/components/common'
import type { CodeEditor as CodeEditorComponent } from '@/components/code-editor'

const LazyCodeEditorImpl = lazy(async () => ({
  default: (await import('@/components/code-editor')).CodeEditor,
}))

export function CodeEditor(props: ComponentProps<typeof CodeEditorComponent>) {
  return (
    <Suspense fallback={<Loading label="Loading editor" />}>
      <LazyCodeEditorImpl {...props} />
    </Suspense>
  )
}
