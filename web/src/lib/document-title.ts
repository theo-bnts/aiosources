import { useEffect } from 'react'

// The browser title goes from the most precise to the most general: the open
// record, its tab, then the page of the menu.
const levels = ['record', 'view', 'page'] as const
const parts: Partial<Record<(typeof levels)[number], string>> = {}

function write() {
  document.title = [...new Set([...levels.map((level) => parts[level]), 'AIOSources'])]
    .filter(Boolean)
    .join(' · ')
}

export function useDocumentTitle(level: (typeof levels)[number], title: string | undefined) {
  useEffect(() => {
    parts[level] = title
    write()
    return () => {
      delete parts[level]
      write()
    }
  }, [level, title])
}
