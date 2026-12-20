import { ArrowClockwiseIcon } from '@phosphor-icons/react'
import { Component, type ReactNode } from 'react'
import { ErrorNotice } from '@/components/common'
import { Button } from '@/components/ui/button'

export class RootBoundary extends Component<{ children: ReactNode }, { error: Error | null }> {
  state = { error: null as Error | null }
  static getDerivedStateFromError(error: Error) {
    return { error }
  }
  render() {
    if (this.state.error)
      return (
        <main className="mx-auto max-w-xl space-y-5 px-6 py-24">
          <h1 className="page-title">The console could not be displayed</h1>
          <p className="page-description">
            Reload the application. Data already saved on the server is not affected.
          </p>
          <ErrorNotice error={this.state.error} />
          <Button onClick={() => window.location.reload()}>
            <ArrowClockwiseIcon aria-hidden="true" />
            Reload application
          </Button>
        </main>
      )
    return this.props.children
  }
}
